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

// Adoption holds "should I depend on this?" signals sourced outside GitHub.
// Currently this is the OpenSSF Scorecard (via deps.dev); module-level import
// counts are a planned addition via the deps.dev BigQuery dataset (the
// pkg.go.dev scrape does not scale and is only accurate for single-package
// modules, so it is intentionally not used here).
type Adoption struct {
	ScorecardScore      float64 // OpenSSF Scorecard overall, 0-10 (-1 = none)
	ScorecardMaintained float64 // the "Maintained" check, 0-10 (-1 = none)
}

const depsDevProjectAPI = "https://api.deps.dev/v3/projects/"

// moduleForProject returns the Go module path used by deps.dev for a catalog
// project. Only GitHub repos are supported (github.com/owner/repo); other hosts
// return "", false.
func moduleForProject(p *catalog.Project) (string, bool) {
	if p.Host != "github" || p.Owner == "" || p.Repo == "" {
		return "", false
	}
	return "github.com/" + p.Owner + "/" + p.Repo, true
}

// Enricher fetches Adoption signals with bounded concurrency and politeness.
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
			a, err := e.fetchScorecard(ctx, j.module)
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
// deps.dev, returning an Adoption. Projects with no Scorecard yield -1 values
// (not an error) so they remain distinguishable from a genuine score of 0.
func (e *Enricher) fetchScorecard(ctx context.Context, module string) (Adoption, error) {
	a := Adoption{ScorecardScore: -1, ScorecardMaintained: -1}

	// projectKey is the module path (github.com/owner/repo), path-escaped whole.
	endpoint := depsDevProjectAPI + url.PathEscape(module)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return a, err
	}

	resp, err := e.HTTPClient.Do(req)
	if err != nil {
		return a, err
	}
	defer resp.Body.Close()

	// A missing project is a normal "no data" outcome, not an error.
	if resp.StatusCode == http.StatusNotFound {
		return a, nil
	}
	if resp.StatusCode != http.StatusOK {
		return a, fmt.Errorf("deps.dev returned %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return a, err
	}

	overall, maintained := parseScorecard(body)
	return Adoption{ScorecardScore: overall, ScorecardMaintained: maintained}, nil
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
