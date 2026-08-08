// Package gather enriches the awesome-go catalog with live GitHub metrics and
// a computed "vitality" score, emitting a deterministic projects.jsonl dataset
// for offline consumption.
//
// It reuses pkg/catalog for README parsing (categories + GitHub/GitLab links)
// and adds a batched GitHub GraphQL fetcher on top, so it does not duplicate
// the site generator's extraction logic.
package gather

// EnrichedProject is the final schema written to the JSONL file. It combines
// the catalog fields (parsed from the README) with live repository metrics and
// a derived vitality score.
type EnrichedProject struct {
	Name         string `json:"name"`
	URL          string `json:"url"`
	Description  string `json:"description"`
	Category     string `json:"category"`
	CategorySlug string `json:"category_slug"`
	Host         string `json:"host"`
	Owner        string `json:"owner"`
	Repo         string `json:"repo"`

	// Metrics — populated only when MetricsOK is true (GitHub repos with a
	// successful GraphQL fetch). GitLab and unreachable repos keep zero values.
	MetricsOK     bool    `json:"metrics_ok"`
	Stars         int     `json:"stars"`
	Forks         int     `json:"forks"`
	OpenIssues    int     `json:"open_issues"`
	OpenPRs       int     `json:"open_prs"`
	License       string  `json:"license"`
	Archived      bool    `json:"archived"`
	LastPushedAt  string  `json:"last_pushed_at"`
	VitalityScore float64 `json:"vitality_score"`
}

// GraphQLRequest is the POST body sent to the GitHub GraphQL endpoint.
type GraphQLRequest struct {
	Query string `json:"query"`
}

// GraphQLResponse is the top-level GraphQL reply. Data is keyed by the per-repo
// alias (r0, r1, …); a null repository (renamed/deleted/private) appears as a
// zero-value RepositoryData plus an entry in Errors.
type GraphQLResponse struct {
	Data   map[string]RepositoryData `json:"data"`
	Errors []struct {
		Type    string   `json:"type"`
		Path    []string `json:"path"`
		Message string   `json:"message"`
	} `json:"errors,omitempty"`
}

// RepositoryData mirrors the subset of GitHub's Repository object we request.
type RepositoryData struct {
	NameWithOwner  string `json:"nameWithOwner"`
	Description    string `json:"description"`
	StargazerCount int    `json:"stargazerCount"`
	ForkCount      int    `json:"forkCount"`
	PushedAt       string `json:"pushedAt"`
	IsArchived     bool   `json:"isArchived"`
	Issues         Count  `json:"issues"`
	PullRequests   Count  `json:"pullRequests"`
	LicenseInfo    *struct {
		SpdxID string `json:"spdxId"`
		Name   string `json:"name"`
	} `json:"licenseInfo"`
}

// Count is the GraphQL totalCount wrapper used by connections (issues, PRs).
type Count struct {
	TotalCount int `json:"totalCount"`
}
