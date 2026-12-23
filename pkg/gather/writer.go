package gather

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/avelino/awesome-go/pkg/catalog"
)

// Assemble merges parsed catalog projects with fetched GitHub metrics into the
// final EnrichedProject slice, computing each vitality score as of now. The
// optional adoption map (keyed by lowercased "owner/repo") layers in deps.dev
// Scorecard signals, and the optional imports map (keyed by module path) layers
// in deps.dev import counts; pass nil to skip either. The result is sorted by
// URL for deterministic, merge-friendly output.
func Assemble(projects []*catalog.Project, metrics map[string]RepositoryData, adoption map[string]Adoption, imports ImportCounts, now time.Time) []EnrichedProject {
	out := make([]EnrichedProject, 0, len(projects))

	for _, p := range projects {
		ep := EnrichedProject{
			Name:         p.Title,
			URL:          p.URL,
			Description:  cleanDescription(p.Title, p.Description),
			Category:     p.CategoryTitle,
			CategorySlug: p.CategorySlug,
			Host:         p.Host,
			Owner:        p.Owner,
			Repo:         p.Repo,
			// -1 = not computed; overridden by enrichment/imports when present.
			ScorecardScore:      -1,
			ScorecardMaintained: -1,
			ImportedBy:          -1,
			DependentRepos:      -1,
		}

		data, haveMetrics := metrics[repoKey(p.Owner, p.Repo)]
		if haveMetrics {
			ep.MetricsOK = true
			ep.Stars = data.StargazerCount
			ep.Forks = data.ForkCount
			ep.OpenIssues = data.OpenIssues.TotalCount
			ep.ClosedIssues = data.ClosedIssues.TotalCount
			ep.OpenPRs = data.OpenPRs.TotalCount
			ep.MergedPRs = data.MergedPRs.TotalCount
			ep.ClosedPRs = data.ClosedPRs.TotalCount
			ep.Commits90d = data.commits90d()
			ep.Releases = data.Releases.TotalCount
			ep.LastReleaseAt = data.lastReleaseAt()
			ep.Archived = data.IsArchived
			ep.IsFork = data.IsFork
			ep.CreatedAt = data.CreatedAt
			ep.LastPushedAt = data.PushedAt
			if data.LicenseInfo != nil {
				ep.License = data.LicenseInfo.SpdxID
			}
			ep.IssueResolution = round3(IssueResolution(data))
			ep.PRMergeRate = round3(PRMergeRate(data))
		}

		if a, ok := adoption[repoKey(p.Owner, p.Repo)]; ok {
			ep.AdoptionOK = true
			ep.ScorecardScore = a.ScorecardScore
			ep.ScorecardMaintained = a.ScorecardMaintained
			ep.ImportedBy = a.ImportedBy
			ep.DependentRepos = a.DependentRepos
		}

		// An explicit -imports file (deps.dev BigQuery) overrides imported_by.
		if imports != nil {
			ep.ImportedBy = 0 // computed: default 0, overridden by the module's count
			if module, ok := moduleForProject(p); ok {
				ep.ImportedBy = imports[module]
			}
		}

		// Score last, so it can fold in the adoption signals resolved above.
		if haveMetrics {
			ep.VitalityScore = Vitality(data, ep.ImportedBy, now)
		}

		out = append(out, ep)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].URL != out[j].URL {
			return out[i].URL < out[j].URL
		}
		return out[i].Name < out[j].Name
	})

	return out
}

// cleanDescription strips the leading project name that the README format
// ("* [Name](url) - description.") folds into each list item's text, yielding
// just the human description. If the text is only the name, it returns "".
func cleanDescription(name, raw string) string {
	desc := strings.TrimSpace(raw)
	desc = strings.TrimPrefix(desc, strings.TrimSpace(name))
	desc = strings.TrimLeft(desc, " -–—:\t")
	return strings.TrimSpace(desc)
}

// WriteJSONL writes projects as newline-delimited JSON to path. One object per
// line (not a formatted array) minimizes git merge conflicts.
func WriteJSONL(path string, projects []EnrichedProject) error {
	f, err := os.Create(path)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	defer f.Close()

	enc := json.NewEncoder(f)
	for _, p := range projects {
		if err := enc.Encode(p); err != nil {
			return fmt.Errorf("encode %s: %w", p.URL, err)
		}
	}

	return nil
}

// ReadJSONL loads a dataset written by WriteJSONL.
func ReadJSONL(path string) ([]EnrichedProject, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open dataset: %w", err)
	}
	defer f.Close()

	var projects []EnrichedProject
	dec := json.NewDecoder(f)
	for {
		var p EnrichedProject
		err := dec.Decode(&p)
		if errors.Is(err, io.EOF) {
			return projects, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decode %s record %d: %w", path, len(projects)+1, err)
		}
		projects = append(projects, p)
	}
}
