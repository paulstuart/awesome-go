# Plan: Discover Go Projects Beyond the Awesome-Go List

Status: proposed, not started. Written 2026-12-22 for a session with no prior context.

## Goal of Discovery

Find useful Go libraries that are not on the awesome-go list, collect the same metrics for them, and show them in the dashboard clearly marked as "not on awesome-go".

The underlying need: before writing something new in Go, be able to check whether a well-maintained library already exists. The curated list alone misses many of the most depended-on packages.

## How the Project Works Today

`README.md` is the only source of which projects are included. Nothing scans for new ones.

1. `pkg/catalog` parses `README.md` into projects (name, URL, category, description).
2. `cmd/gather` looks each one up and writes the dataset.
3. `pkg/observatory` renders the dataset into one self-contained HTML page.
4. `.github/workflows/observatory-pages.yaml` publishes that page to <https://paulstuart.github.io/awesome-go/>.

### Existing Data Sources

| Source | Adds | Coverage on 2026-12-22 (3,001 projects) |
|---|---|---|
| GitHub GraphQL | Stars, forks, issues, PRs, releases, commits in 90 days | 2,985 |
| deps.dev | OpenSSF Scorecard | 1,915 have a score |
| ecosyste.ms | Dependent package and repository counts | 1,912 have at least one dependent package |

The 15 GitLab projects are not queried, and `marketplace/actions` is not a repository. Vitality (0-100) is computed locally in `pkg/gather/vitality.go`.

### Existing Code to Reuse

| Location | Use |
|---|---|
| `catalog.Project`, `catalog.ParseRepoURL` | Project identity; rejects non-http(s) links |
| `gather.Fetcher.FetchAll` | Batched GitHub lookups with retries and chunk splitting |
| `gather.Enricher.EnrichAll` | Scorecard and dependents |
| `gather.Assemble` | Combines the lookups and computes vitality |
| `gather.WriteDataset`, `gather.ReadDataset` | The two-file format, joined on `url` |
| `observatory.Render`, `observatory.tmpl.html` | Dashboard |

The dataset is split so refreshes give small diffs: `projects.jsonl` holds what a project is, `metrics.tsv` holds numbers that change. Struct tags on `EnrichedProject` (`json:` or `tsv:`) decide which file a field goes to.

## Discovery Source Findings

These were measured on 2026-12-22.

### ecosyste.ms Ranked by Dependents

This is the recommended primary source:

```text
https://packages.ecosyste.ms/api/v1/registries/proxy.golang.org/packages?sort=dependent_repos_count&order=desc&per_page=100&page=N
```

- The top 300 packages map to 279 distinct repository URLs, and 206 of those were not on the list by exact URL match.
- Unlisted examples: `fsnotify/fsnotify`, `pkg/errors`, `google.golang.org/protobuf`, and much of `golang.org/x`.
- Paging works at least to page 100. Dependent repositories were about 15,000 at rank 1,000, about 600 at rank 5,000, and about 140 at rank 10,000.
- Useful fields: `name` (the module path), `repository_url`, `description`, `licenses`, `keywords_array`, `dependent_packages_count`, `dependent_repos_count`, `latest_release_published_at`, `repo_metadata`, `status`.
- Response headers showed an anonymous limit of 5,000 requests per window, with 0 remaining after that day's work. Read `x-ratelimit-remaining` and `x-ratelimit-reset`, and back off.

The counts appear to include indirect dependencies, so plumbing such as `kr/text` ranks high. High counts also persist for abandoned packages, so rank is not a measure of current quality.

### GitHub Repository Search

This is the recommended secondary source, for projects too new to have dependents.

| Query (all with `language:go archived:false fork:false`) | Results |
|---|---|
| `stars:>=100` | 20,048 |
| `stars:>=500 pushed:>2026-06-22` | 4,017 |
| `stars:>=100 created:>2025-12-22` | 1,755 |

- Of the top 100 repositories created since 2025-06-22 with 500+ stars, 99 were not listed. The top results were mostly AI coding agents and proxies, not importable libraries.
- GitHub search returns at most 1,000 results per query, so larger sets must be split by star or creation-date range.
- `topic:golang topic:library stars:>=50` returned only 134, so topics alone miss most libraries.

### Go Module Index

`https://index.golang.org/index` lists every newly published module version with no quality signal. It is not recommended as a source.

## Proposed Design

Keep curated and discovered projects in separate files, so upstream list updates and discovery runs never disturb each other.

```text
ecosyste.ms by dependents --+
                            +--> normalize, dedupe, filter --> candidates --> existing lookups --> candidates.jsonl
GitHub search (new repos) --+                                                                      candidates_metrics.tsv
```

### Discovery Components

- `pkg/discover` (new): one source type per API, plus normalization, deduplication and filtering. Pass in the HTTP client so tests use canned responses.
- `cmd/discover` (new): runs the sources, then the existing lookups, and writes the two candidate files. Provide `-limit`, `-min-dependents`, `-min-stars`, `-created-since` and `-dry-run`.
- `pkg/gather`: small changes for module paths and new fields.
- `pkg/observatory`: accepts both datasets and labels where each project came from.

### New Dataset Fields

| Field | File | Meaning |
|---|---|---|
| `module` | jsonl | Go module path used for dependents lookups |
| `found_by` | jsonl | `dependents`, `github-search`, or both |
| `topics` | jsonl | GitHub repository topics |

Prefer a candidate-specific type that embeds `EnrichedProject`. First check how the reflection code in `dataset.go` treats embedded structs. Adding fields directly to `EnrichedProject` would rewrite every line of `projects.jsonl`.

## Implementation Steps

Each step should leave tests passing and be its own commit.

### Step 1: Discover Packages by Dependents

- Fetch pages in order, honoring the rate-limit headers, with a descriptive User-Agent that contains no personal details.
- Parse into candidates and stop at `-limit` or `-min-dependents`.
- **Done when:** a dry run lists the top 300 packages and tests cover paging, rate limiting and malformed rows.

### Step 2: Normalize and Deduplicate Candidates

- Map known vanity hosts to GitHub: `cs.opensource.google/go/x/NAME` and `go.googlesource.com/NAME` to `github.com/golang/NAME`. Report unknown hosts instead of dropping them silently.
- Merge modules that share a repository, such as `/v2` paths and submodules. Keep the module with the most dependents. Do not add the counts together, because the same dependents may appear in each.
- Compare owner and repo case-insensitively.
- Resolve renames with GitHub's `nameWithOwner` for both candidates and listed projects, then compare again.
- **Done when:** tests cover each case, and a hand check of 30 "unlisted" results finds none already on the list.

### Step 3: Filter Candidates

- Drop archived, disabled, empty and forked repositories, and anything already listed.
- Do not drop on `isFork` alone if the project has many dependents: some maintained successors began as forks. Send those to a review report.
- Require an importable package for GitHub search results. A `go.mod` alone is not enough, since applications have one too. Start by requiring at least one dependent package or a root package that is not `main`.
- Log how many candidates each rule removed.
- **Done when:** the run prints a count per rule and the totals add up.

### Step 4: Look Up Candidate Metrics

- `moduleForProject` in `pkg/gather/adoption.go` assumes the module path is `github.com/OWNER/REPO`. That is wrong for `gopkg.in/yaml.v3` or `google.golang.org/protobuf`, and would record missing or misleading dependents. Use the discovered `module` for ecosyste.ms and keep the GitHub path for Scorecard.
- Reuse the dependents counts from step 1 instead of requesting them again.
- Write the two candidate files with stable ordering.
- **Done when:** protobuf and yaml.v3 show their real dependents, and a second write of the same data gives no diff.

### Step 5: Add GitHub Search

- Split queries by date or star range to stay under 1,000 results each, and report any range that still hits the cap.
- Merge with the dependents results and set `found_by`.
- **Done when:** a project found by both sources appears once.

### Step 6: Assign Candidate Categories

- Use GitHub topics with a small, reviewable topic-to-category table.
- Leave everything else as "Uncategorized". Do not guess.
- **Done when:** the run reports what share was categorized and a 30-project hand check looks right.

### Step 7: Show Candidates in the Dashboard

- Add a filter: on awesome-go, discovered, or all. Default to awesome-go so the current page does not change for existing visitors.
- Give discovered rows a text label, not color alone.
- Keep the headline statistics separate for the two groups.
- Compare page size and load time before and after, since all data is embedded in the page.
- Add the candidate files and any new inputs to the `paths` list in `observatory-pages.yaml`, or data-only updates will not deploy.
- **Done when:** sorting, search, multi-category selection and the new filter work together in a real browser.

### Step 8: Document Discovery

- Update `cmd/gather/README.md` and `AGENTS.md`, and add usage notes for `cmd/discover`.
- State on the dashboard that discovered projects are not vetted by awesome-go.

## Suggested First Version

Steps 1 to 4 with `-limit 1000`, then review the output by hand before building the rest. The review will show whether the filters are good enough and where the dependents cutoff should be.

## Open Questions for the Owner

1. How many discovered projects are wanted: hundreds of strong ones, or thousands?
2. Should popular applications be included, or only importable libraries? This plan assumes libraries only.
3. Should `golang.org/x` packages appear? They are official and useful, but not third-party discoveries.
4. Should refreshes stay manual or run on a schedule?

## Working Rules and Pitfalls

### Decisions Already Made

- The project is not being merged upstream. Do not merge upstream's code. Take only its `README.md`, and add the dashboard link line above `## Contents` again.
- Keep datasets as plain text, with changing metrics in TSV.
- `README.md` stays the curated list. Discovered projects do not go into it.

### Testing Safely

- Run `go test ./pkg/...` and `go test main_test.go main.go`.
- Do not run `go test ./...` at the repository root. It includes upstream's `TestStaleRepository`, which crawls every listed repository and then tries to open an issue on `avelino/awesome-go`.
- Build the dashboard locally with `AWESOME_SKIP_FETCH=1 go run .`, which writes `out/observatory/index.html`. Do not commit `out/`.

### Fetching Safely

- Refresh the curated dataset with `GITHUB_TOKEN=$(gh auth token) go run ./cmd/gather -enrich`. A sequential run took about 15 minutes.
- Three parallel GitHub fetches hit the secondary rate limit. Two were fine and took about 5 minutes.
- GitHub can return errors for some repositories inside a successful response. Only `NOT_FOUND` means a repository is gone; the fetcher already retries the rest.
- ecosyste.ms is donation-funded. Keep concurrency modest and cache pages while developing.
- `cmd/gather` stops GitHub fetching after 25 minutes, so check the timing before looking up thousands of candidates.

### Security of Discovered Data

Names, descriptions and topics from discovery are untrusted input that nobody has reviewed. The dashboard escapes text and allows only http(s) links; keep that and test it with hostile values. The older category and project page templates do not escape text, so do not send discovered projects through them.

### Workflow Side Effects

Pushing to `main` also starts upstream's `site-deploy` workflow. The fork has no Netlify credentials, so it cannot publish. Disabling it was suggested but not yet decided.
