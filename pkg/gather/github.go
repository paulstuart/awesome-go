package gather

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/avelino/awesome-go/pkg/catalog"
)

const (
	githubGraphQLEndpoint = "https://api.github.com/graphql"
	// DefaultBatchSize is the number of repositories aliased into a single
	// GraphQL request. GitHub caps node/point complexity, so keep this modest.
	DefaultBatchSize = 50
)

// repoKey is the canonical map key for a fetched repo: lowercased "owner/repo".
func repoKey(owner, repo string) string {
	return strings.ToLower(owner + "/" + repo)
}

// Fetcher performs batched GitHub GraphQL metric lookups.
type Fetcher struct {
	Token      string
	BatchSize  int
	HTTPClient *http.Client
}

// NewFetcher returns a Fetcher configured with sensible defaults. token must be
// a GitHub PAT — GitHub's GraphQL API rejects unauthenticated requests.
func NewFetcher(token string) *Fetcher {
	return &Fetcher{
		Token:      token,
		BatchSize:  DefaultBatchSize,
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// FetchAll enriches every GitHub project in projects with live metrics,
// returning a map keyed by lowercased "owner/repo". Non-GitHub projects are
// ignored (their metrics stay unavailable). Repos that GitHub returns as null
// (renamed/deleted/private) are simply absent from the result map.
func (f *Fetcher) FetchAll(ctx context.Context, projects []*catalog.Project) (map[string]RepositoryData, error) {
	if f.Token == "" {
		return nil, fmt.Errorf("gather: a GitHub token is required (set GITHUB_TOKEN); GraphQL rejects unauthenticated requests")
	}

	// Collect unique GitHub repos, preserving order for deterministic batching.
	var batch []*catalog.Project
	seen := make(map[string]bool)
	for _, p := range projects {
		if p.Host != "github" {
			continue
		}
		k := repoKey(p.Owner, p.Repo)
		if seen[k] {
			continue
		}
		seen[k] = true
		batch = append(batch, p)
	}

	results := make(map[string]RepositoryData, len(batch))
	size := f.BatchSize
	if size <= 0 {
		size = DefaultBatchSize
	}

	// Window for the commit-activity signal (commits in the last 90 days).
	since := time.Now().AddDate(0, 0, -90).UTC().Format(time.RFC3339)

	for start := 0; start < len(batch); start += size {
		end := min(start+size, len(batch))
		chunk := batch[start:end]

		data, err := f.fetchChunk(ctx, chunk, since)
		if err != nil {
			return results, fmt.Errorf("fetch batch %d-%d: %w", start, end, err)
		}
		maps.Copy(results, data)
	}

	return results, nil
}

// maxRetries is the number of extra attempts for a batch on a transient error
// (network failure or a 429/5xx from GitHub) before giving up.
const maxRetries = 4

// fetchChunk builds an aliased query for chunk, executes it (with retry on
// transient errors), and maps the aliases back to "owner/repo" keys.
func (f *Fetcher) fetchChunk(ctx context.Context, chunk []*catalog.Project, since string) (map[string]RepositoryData, error) {
	query, aliasToKey := buildQuery(chunk, since)

	body, err := json.Marshal(GraphQLRequest{Query: query})
	if err != nil {
		return nil, fmt.Errorf("marshal query: %w", err)
	}

	raw, err := f.doWithRetry(ctx, body)
	if err != nil {
		return nil, err
	}

	var gqlResp GraphQLResponse
	if err := json.Unmarshal(raw, &gqlResp); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	out := make(map[string]RepositoryData, len(chunk))
	for alias, data := range gqlResp.Data {
		// Null repositories decode to a zero value; skip them.
		if data.NameWithOwner == "" && data.PushedAt == "" {
			continue
		}
		if key, ok := aliasToKey[alias]; ok {
			out[key] = data
		}
	}

	return out, nil
}

// doWithRetry POSTs body to the GraphQL endpoint, retrying on transient errors
// (network failures and 429/5xx responses) with exponential backoff. It returns
// the raw 200 response body, or the last error after exhausting retries.
func (f *Fetcher) doWithRetry(ctx context.Context, body []byte) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= maxRetries; attempt++ {
		if attempt > 0 {
			// Exponential backoff: 1s, 2s, 4s, 8s (context-aware).
			backoff := time.Duration(1<<(attempt-1)) * time.Second
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubGraphQLEndpoint, bytes.NewReader(body))
		if err != nil {
			return nil, fmt.Errorf("create request: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+f.Token)
		req.Header.Set("Content-Type", "application/json")

		resp, err := f.HTTPClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("execute request: %w", err)
			continue // network error — retry
		}

		raw, readErr := io.ReadAll(resp.Body)
		resp.Body.Close()
		if readErr != nil {
			lastErr = fmt.Errorf("read response: %w", readErr)
			continue
		}

		if resp.StatusCode == http.StatusOK {
			return raw, nil
		}

		lastErr = fmt.Errorf("github returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		if !isTransientStatus(resp.StatusCode) {
			return nil, lastErr // permanent (e.g. 401/403) — do not retry
		}
	}
	return nil, fmt.Errorf("giving up after %d retries: %w", maxRetries, lastErr)
}

// isTransientStatus reports whether an HTTP status is worth retrying.
func isTransientStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, // 429
		http.StatusInternalServerError, // 500
		http.StatusBadGateway,          // 502
		http.StatusServiceUnavailable,  // 503
		http.StatusGatewayTimeout:      // 504
		return true
	}
	return false
}

// buildQuery constructs a single GraphQL document aliasing each repo as r0,
// r1, … and returns the alias→"owner/repo" mapping needed to demux the reply.
// since bounds the commit-activity window (RFC 3339); connection counts that
// reuse the same field (issues, pullRequests) are aliased so they can coexist.
func buildQuery(chunk []*catalog.Project, since string) (query string, aliasToKey map[string]string) {
	aliasToKey = make(map[string]string, len(chunk))

	var b strings.Builder
	b.WriteString("query {\n")
	for i, p := range chunk {
		alias := "r" + strconv.Itoa(i)
		aliasToKey[alias] = repoKey(p.Owner, p.Repo)
		fmt.Fprintf(&b, "  %s: repository(owner: %s, name: %s) {\n", alias, strconv.Quote(p.Owner), strconv.Quote(p.Repo))
		b.WriteString("    nameWithOwner\n")
		b.WriteString("    description\n")
		b.WriteString("    stargazerCount\n")
		b.WriteString("    forkCount\n")
		b.WriteString("    pushedAt\n")
		b.WriteString("    createdAt\n")
		b.WriteString("    isArchived\n")
		b.WriteString("    isFork\n")
		b.WriteString("    isEmpty\n")
		b.WriteString("    isDisabled\n")
		b.WriteString("    licenseInfo { spdxId name }\n")
		b.WriteString("    openIssues: issues(states: OPEN) { totalCount }\n")
		b.WriteString("    closedIssues: issues(states: CLOSED) { totalCount }\n")
		b.WriteString("    openPRs: pullRequests(states: OPEN) { totalCount }\n")
		b.WriteString("    mergedPRs: pullRequests(states: MERGED) { totalCount }\n")
		b.WriteString("    closedPRs: pullRequests(states: CLOSED) { totalCount }\n")
		b.WriteString("    releases(first: 1, orderBy: {field: CREATED_AT, direction: DESC}) {\n")
		b.WriteString("      totalCount\n")
		b.WriteString("      nodes { publishedAt tagName }\n")
		b.WriteString("    }\n")
		fmt.Fprintf(&b, "    defaultBranchRef { target { ... on Commit { history(since: %s) { totalCount } } } }\n", strconv.Quote(since))
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")

	return b.String(), aliasToKey
}
