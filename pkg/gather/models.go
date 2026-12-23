// Package gather enriches the awesome-go catalog with live GitHub metrics and
// a computed "vitality" score, emitting a deterministic dataset
// (projects.jsonl plus metrics.tsv) for offline consumption.
//
// It reuses pkg/catalog for README parsing (categories + GitHub/GitLab links)
// and adds a batched GitHub GraphQL fetcher on top, so it does not duplicate
// the site generator's extraction logic.
package gather

// EnrichedProject is one record of the dataset. It combines the catalog fields
// (parsed from the README) with live repository metrics and a derived vitality
// score.
//
// It is stored across two files, so that a metrics refresh, which touches
// nearly every project, does not bury real changes to the list: fields with a
// json name go to projects.jsonl, fields with a tsv name to metrics.tsv.
type EnrichedProject struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	CategorySlug string `json:"category_slug"`
	Host         string `json:"host"`
	Owner        string `json:"owner"`
	Repo         string `json:"repo"`

	// Repository facts that rarely change; from GitHub, so also zero-valued when
	// MetricsOK is false.
	License   string `json:"license"`
	Archived  bool   `json:"archived"`
	IsFork    bool   `json:"is_fork"`
	CreatedAt string `json:"created_at"`

	// Metrics — populated only when MetricsOK is true (GitHub repos with a
	// successful GraphQL fetch). GitLab and unreachable repos keep zero values.
	MetricsOK     bool   `json:"-" tsv:"metrics_ok"`
	Stars         int    `json:"-" tsv:"stars"`
	Forks         int    `json:"-" tsv:"forks"`
	OpenIssues    int    `json:"-" tsv:"open_issues"`
	ClosedIssues  int    `json:"-" tsv:"closed_issues"`
	OpenPRs       int    `json:"-" tsv:"open_prs"`
	MergedPRs     int    `json:"-" tsv:"merged_prs"`
	ClosedPRs     int    `json:"-" tsv:"closed_prs"`
	Commits90d    int    `json:"-" tsv:"commits_90d"`
	Releases      int    `json:"-" tsv:"releases"`
	LastReleaseAt string `json:"-" tsv:"last_release_at"`
	LastPushedAt  string `json:"-" tsv:"last_pushed_at"`

	// Derived signals (exposed for search/filtering).
	IssueResolution float64 `json:"-" tsv:"issue_resolution"` // closed / (open+closed)
	PRMergeRate     float64 `json:"-" tsv:"pr_merge_rate"`    // merged / (merged+closed-unmerged)
	VitalityScore   float64 `json:"-" tsv:"vitality_score"`   // 0-100 blended health

	// Adoption signals — populated only by the opt-in deps.dev enrichment pass
	// (see AdoptionOK). Scorecard values are -1 when the project has no OpenSSF
	// Scorecard.
	AdoptionOK          bool    `json:"-" tsv:"adoption_ok"`
	ScorecardScore      float64 `json:"-" tsv:"scorecard_score"`
	ScorecardMaintained float64 `json:"-" tsv:"scorecard_maintained"`

	// ImportedBy is the count of distinct packages depending on this module.
	// The -enrich pass fills it from ecosyste.ms; a -imports file (deps.dev
	// BigQuery) overrides it when supplied. -1 means "not computed", distinct
	// from a genuine 0. DependentRepos is the analogous count of dependent
	// repositories (ecosyste.ms only).
	ImportedBy     int `json:"-" tsv:"imported_by"`
	DependentRepos int `json:"-" tsv:"dependent_repos"`
}

// GraphQLRequest is the POST body sent to the GitHub GraphQL endpoint.
type GraphQLRequest struct {
	Query string `json:"query"`
}

// GraphQLResponse is the top-level GraphQL reply. Data is keyed by the per-repo
// alias (r0, r1, …). A null repository appears as a zero-value RepositoryData
// plus an entry in Errors: type NOT_FOUND when it is deleted or private, any
// other type when GitHub failed to answer for it (e.g. a timeout).
type GraphQLResponse struct {
	Data   map[string]RepositoryData `json:"data"`
	Errors []struct {
		Type    string `json:"type"`
		Path    []any  `json:"path"` // field names and list indexes
		Message string `json:"message"`
	} `json:"errors,omitempty"`
}

// RepositoryData mirrors the subset of GitHub's Repository object we request.
// Connection fields are aliased in the query (openIssues, closedIssues, …) so
// several counts of the same underlying field can coexist in one selection.
type RepositoryData struct {
	NameWithOwner  string `json:"nameWithOwner"`
	Description    string `json:"description"`
	StargazerCount int    `json:"stargazerCount"`
	ForkCount      int    `json:"forkCount"`
	PushedAt       string `json:"pushedAt"`
	CreatedAt      string `json:"createdAt"`
	IsArchived     bool   `json:"isArchived"`
	IsFork         bool   `json:"isFork"`
	IsEmpty        bool   `json:"isEmpty"`
	IsDisabled     bool   `json:"isDisabled"`

	OpenIssues   Count `json:"openIssues"`
	ClosedIssues Count `json:"closedIssues"`
	OpenPRs      Count `json:"openPRs"`
	MergedPRs    Count `json:"mergedPRs"`
	ClosedPRs    Count `json:"closedPRs"`

	Releases struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			PublishedAt string `json:"publishedAt"`
			TagName     string `json:"tagName"`
		} `json:"nodes"`
	} `json:"releases"`

	// DefaultBranchRef is nil for empty repositories.
	DefaultBranchRef *struct {
		Target struct {
			History Count `json:"history"`
		} `json:"target"`
	} `json:"defaultBranchRef"`

	LicenseInfo *struct {
		SpdxID string `json:"spdxId"`
		Name   string `json:"name"`
	} `json:"licenseInfo"`
}

// commits90d returns the number of commits on the default branch within the
// query's since-window (0 when the branch ref is absent).
func (r RepositoryData) commits90d() int {
	if r.DefaultBranchRef == nil {
		return 0
	}
	return r.DefaultBranchRef.Target.History.TotalCount
}

// lastReleaseAt returns the publish timestamp of the most recent release, if any.
func (r RepositoryData) lastReleaseAt() string {
	if len(r.Releases.Nodes) == 0 {
		return ""
	}
	return r.Releases.Nodes[0].PublishedAt
}

// Count is the GraphQL totalCount wrapper used by connections (issues, PRs).
type Count struct {
	TotalCount int `json:"totalCount"`
}
