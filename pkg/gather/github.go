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

	for start := 0; start < len(batch); start += size {
		end := min(start+size, len(batch))
		chunk := batch[start:end]

		data, err := f.fetchChunk(ctx, chunk)
		if err != nil {
			return results, fmt.Errorf("fetch batch %d-%d: %w", start, end, err)
		}
		maps.Copy(results, data)
	}

	return results, nil
}

// fetchChunk builds an aliased query for chunk, executes it, and maps the
// aliases back to "owner/repo" keys.
func (f *Fetcher) fetchChunk(ctx context.Context, chunk []*catalog.Project) (map[string]RepositoryData, error) {
	query, aliasToKey := buildQuery(chunk)

	body, err := json.Marshal(GraphQLRequest{Query: query})
	if err != nil {
		return nil, fmt.Errorf("marshal query: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubGraphQLEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+f.Token)
	req.Header.Set("Content-Type", "application/json")

	resp, err := f.HTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github returned %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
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

// buildQuery constructs a single GraphQL document aliasing each repo as r0,
// r1, … and returns the alias→"owner/repo" mapping needed to demux the reply.
func buildQuery(chunk []*catalog.Project) (query string, aliasToKey map[string]string) {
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
		b.WriteString("    isArchived\n")
		b.WriteString("    licenseInfo { spdxId name }\n")
		b.WriteString("    issues(states: OPEN) { totalCount }\n")
		b.WriteString("    pullRequests(states: OPEN) { totalCount }\n")
		b.WriteString("  }\n")
	}
	b.WriteString("}\n")

	return b.String(), aliasToKey
}
