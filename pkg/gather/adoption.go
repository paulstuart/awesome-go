package gather

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/avelino/awesome-go/pkg/catalog"
)

// Adoption holds "should I depend on this?" signals sourced outside GitHub:
// the OpenSSF Scorecard (deps.dev) and module-level dependent counts
// (ecosyste.ms). Both are free, unauthenticated public APIs.
type Adoption struct {
	ScorecardScore      float64 // OpenSSF Scorecard overall, 0-10 (-1 = none)
	ScorecardMaintained float64 // the "Maintained" check, 0-10 (-1 = none)
	ImportedBy          int     // distinct dependent packages (-1 = unavailable)
	DependentRepos      int     // distinct dependent repositories (-1 = unavailable)
}

const (
	depsDevProjectAPI = "https://api.deps.dev/v3/projects/"
	// ecosyste.ms indexes the Go module proxy under this registry.
	ecosystemsPackageAPI = "https://packages.ecosyste.ms/api/v1/registries/proxy.golang.org/packages/"
	userAgent            = "awesome-go-gather/1.0 (+https://github.com/avelino/awesome-go)"
)

// moduleForProject returns the Go module path used by deps.dev / ecosyste.ms
// for a catalog project. Only GitHub repos are supported (github.com/owner/repo);
// other hosts return "", false.
func moduleForProject(p *catalog.Project) (string, bool) {
	if p.Host != "github" || p.Owner == "" || p.Repo == "" {
		return "", false
	}
	return "github.com/" + p.Owner + "/" + p.Repo, true
}

// Enricher fetches Adoption signals with bounded concurrency and politeness.
// Both upstreams are public; ecosyste.ms is donation-funded FOSS infrastructure,
// so concurrency is kept modest and every request is identified via User-Agent.
type Enricher struct {
	HTTPClient  *http.Client
	Concurrency int
}

// NewEnricher returns an Enricher with sensible, polite defaults.
func NewEnricher() *Enricher {
	return &Enricher{
		HTTPClient:  &http.Client{Timeout: 20 * time.Second},
		Concurrency: 8,
	}
}

// EnrichAll fetches Adoption for every GitHub project, keyed by lowercased
// "owner/repo". Non-GitHub hosts are skipped. Per-project errors are collected
// and returned; they do not abort the run, since partial data is still useful.
func (e *Enricher) EnrichAll(ctx context.Context, projects []*catalog.Project) (map[string]Adoption, []error) {
	type job struct {
		key    string
		module string
	}

	var jobs []job
	seen := make(map[string]bool)
	for _, p := range projects {
		module, ok := moduleForProject(p)
		if !ok {
			continue
		}
		k := repoKey(p.Owner, p.Repo)
		if seen[k] {
			continue
		}
		seen[k] = true
		jobs = append(jobs, job{key: k, module: module})
	}

	conc := e.Concurrency
	if conc <= 0 {
		conc = 8
	}

	var (
		mu      sync.Mutex
		results = make(map[string]Adoption, len(jobs))
		errs    []error
		wg      sync.WaitGroup
	)
	ch := make(chan job)

	worker := func() {
		defer wg.Done()
		for j := range ch {
			a, err := e.fetchAdoption(ctx, j.module)
			mu.Lock()
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", j.module, err))
			} else {
				results[j.key] = a
			}
			mu.Unlock()
		}
	}

	wg.Add(conc)
	for range conc {
		go worker()
	}
	for _, j := range jobs {
		select {
		case <-ctx.Done():
			close(ch)
			wg.Wait()
			return results, append(errs, ctx.Err())
		case ch <- j:
		}
	}
	close(ch)
	wg.Wait()

	return results, errs
}

// fetchAdoption gathers both signals for one module. A miss on either source is
// not fatal — the other still populates. An error is returned only when both
// sources fail, so the module is recorded whenever any data was obtained.
func (e *Enricher) fetchAdoption(ctx context.Context, module string) (Adoption, error) {
	a := Adoption{ScorecardScore: -1, ScorecardMaintained: -1, ImportedBy: -1, DependentRepos: -1}

	score, maintained, scErr := e.fetchScorecard(ctx, module)
	if scErr == nil {
		a.ScorecardScore = score
		a.ScorecardMaintained = maintained
	}

	imported, repos, ecErr := e.fetchDependents(ctx, module)
	if ecErr == nil {
		a.ImportedBy = imported
		a.DependentRepos = repos
	}

	if scErr != nil && ecErr != nil {
		return a, fmt.Errorf("scorecard: %v; dependents: %v", scErr, ecErr)
	}
	return a, nil
}

// get issues a GET with the shared User-Agent and returns the body on 200, a
// nil body on 404 (a normal "no data" outcome), or an error otherwise.
func (e *Enricher) get(ctx context.Context, endpoint string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)

	resp, err := e.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("returned %d", resp.StatusCode)
	}
	return io.ReadAll(resp.Body)
}

// scorecardResponse is the subset of the deps.dev project endpoint we use.
type scorecardResponse struct {
	Scorecard struct {
		OverallScore float64 `json:"overallScore"`
		Checks       []struct {
			Name  string  `json:"name"`
			Score float64 `json:"score"`
		} `json:"checks"`
	} `json:"scorecard"`
}

// fetchScorecard fetches the OpenSSF Scorecard for a module's project from
// deps.dev. Projects with no Scorecard yield -1 values (not an error) so they
// remain distinguishable from a genuine score of 0.
func (e *Enricher) fetchScorecard(ctx context.Context, module string) (overall, maintained float64, err error) {
	// projectKey is the module path (github.com/owner/repo), path-escaped whole.
	body, err := e.get(ctx, depsDevProjectAPI+url.PathEscape(module))
	if err != nil {
		return -1, -1, err
	}
	if body == nil {
		return -1, -1, nil // 404 — no project
	}
	overall, maintained = parseScorecard(body)
	return overall, maintained, nil
}

// parseScorecard pulls the overall score and the "Maintained" check score from
// a deps.dev project response. When no Scorecard is present (the checks array
// is empty), both values are -1 to distinguish "unscored" from a real 0.
func parseScorecard(body []byte) (overall, maintained float64) {
	var r scorecardResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return -1, -1
	}
	if len(r.Scorecard.Checks) == 0 {
		return -1, -1 // no scorecard computed for this project
	}
	maintained = -1
	for _, c := range r.Scorecard.Checks {
		if c.Name == "Maintained" {
			maintained = c.Score
			break
		}
	}
	return r.Scorecard.OverallScore, maintained
}

// ecosystemsResponse is the subset of the ecosyste.ms package endpoint we use.
// Pointers distinguish an absent/null count from a genuine 0.
type ecosystemsResponse struct {
	DependentPackagesCount *int `json:"dependent_packages_count"`
	DependentReposCount    *int `json:"dependent_repos_count"`
}

// fetchDependents fetches module-level dependent counts from ecosyste.ms. Go
// dependencies are module-level, so these counts aggregate correctly across a
// module's sub-packages (unlike scraping pkg.go.dev's per-import-path page).
func (e *Enricher) fetchDependents(ctx context.Context, module string) (importedBy, dependentRepos int, err error) {
	body, err := e.get(ctx, ecosystemsPackageAPI+url.PathEscape(module))
	if err != nil {
		return -1, -1, err
	}
	if body == nil {
		return -1, -1, nil // 404 — not indexed
	}
	importedBy, dependentRepos = parseDependents(body)
	return importedBy, dependentRepos, nil
}

// parseDependents extracts dependent counts; a null/absent count yields -1.
func parseDependents(body []byte) (importedBy, dependentRepos int) {
	var r ecosystemsResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return -1, -1
	}
	importedBy, dependentRepos = -1, -1
	if r.DependentPackagesCount != nil {
		importedBy = *r.DependentPackagesCount
	}
	if r.DependentReposCount != nil {
		dependentRepos = *r.DependentReposCount
	}
	return importedBy, dependentRepos
}
