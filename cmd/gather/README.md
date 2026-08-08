# gather

`gather` builds an offline, searchable dataset of every project listed in the
awesome-go `README.md`. It enriches each entry with live GitHub metrics and a
computed **vitality** score, then writes a deterministic
[`projects.jsonl`](../../projects.jsonl) at the repository root.

It is an **opt-in** utility, fully isolated from the static-site build and CI.
It never modifies `README.md`.

## Why

The README is the canonical list, but it is prose. `gather` turns it into
structured data you can query without scraping — useful for answering "does a
well-maintained library already exist for X?" before writing your own.

## Usage

`gather` needs a GitHub token because GitHub's GraphQL API rejects
unauthenticated requests. Any token with public read scope works.

```sh
# with an explicit token
GITHUB_TOKEN=ghp_xxx go run ./cmd/gather

# or reuse the gh CLI's token
GITHUB_TOKEN=$(gh auth token) go run ./cmd/gather

# parse + report only, no network (fast sanity check)
go run ./cmd/gather -dry-run
```

### Flags

| Flag       | Default          | Description                              |
| ---------- | ---------------- | ---------------------------------------- |
| `-readme`  | `README.md`      | Path to the awesome-go README.           |
| `-out`     | `projects.jsonl` | Path to write the JSONL dataset.         |
| `-batch`   | `50`             | Repositories per GraphQL request.        |
| `-dry-run` | `false`          | Parse and report only; skip the network. |

## Output schema

One JSON object per line (JSON Lines), sorted by `url` for deterministic,
merge-friendly diffs. One object per line means a metric refresh changes only
the lines that actually moved, which git deltas cheaply — do **not** commit a
compressed variant, which defeats that.

| Field            | Type    | Notes                                                  |
| ---------------- | ------- | ------------------------------------------------------ |
| `name`           | string  | Link title from the README.                            |
| `url`            | string  | Project URL as listed.                                 |
| `description`    | string  | README description, with the leading name stripped.    |
| `category`       | string  | The most specific category the project appears under.  |
| `category_slug`  | string  | Slugified category.                                    |
| `host`           | string  | `github` or `gitlab`.                                  |
| `owner` / `repo` | string  | Parsed from the URL.                                   |
| `metrics_ok`     | bool    | `true` when live metrics were fetched (GitHub only).   |
| `stars`          | int     | Stargazer count.                                       |
| `forks`          | int     | Fork count.                                            |
| `open_issues`    | int     | Open issues.                                           |
| `open_prs`       | int     | Open pull requests.                                    |
| `license`        | string  | SPDX id (e.g. `MIT`), when known.                      |
| `archived`       | bool    | Whether the repo is archived.                          |
| `last_pushed_at` | string  | RFC 3339 timestamp of the last push.                   |
| `vitality_score` | float   | 0–100 health score (see below).                        |

Non-GitHub projects (GitLab links) and repositories GitHub returns as `null`
(renamed, deleted, or private) keep `metrics_ok: false` with zero-valued
metrics; they are still present in the dataset with their catalog fields.

### Querying

```sh
# every actively-maintained MIT-licensed project, most vital first
jq -c 'select(.license=="MIT" and .vitality_score>80)' projects.jsonl \
  | jq -s 'sort_by(-.vitality_score)[] | {name, stars, vitality_score, url}'

# what exists for "queue"?
grep -i queue projects.jsonl | jq '{name, category, stars, url}'
```

## Vitality score

A transparent 0–100 blend of three signals (weights sum to 100). Archived
repositories always score 0.

| Component     | Weight | Definition                                                             |
| ------------- | ------ | ---------------------------------------------------------------------- |
| Recency       | 45     | Linear decay from 1.0 (pushed today) to 0.0 at ~2 years since push.    |
| Popularity    | 35     | `log10(stars)` normalized so ~50k stars saturates to 1.0.              |
| Maintenance   | 20     | 1.0 with no open issues, decaying as the backlog grows relative to stars. |

The maintenance term divides open issues by `stars + 50`, so popular projects
are not penalized for simply attracting more reports, and low-star projects are
not judged too harshly on a single open issue. The formula lives in
[`vitality.go`](../../pkg/gather/vitality.go) and is unit-tested.

## Design

`gather` reuses [`pkg/catalog`](../../pkg/catalog) — the same goquery + markdown
pipeline the static site uses — for README parsing, so it does not duplicate
link/category extraction. On top of that it adds:

- [`github.go`](../../pkg/gather/github.go) — batched GitHub GraphQL fetching
  (aliased `r0..rN` per request).
- [`vitality.go`](../../pkg/gather/vitality.go) — the scoring above.
- [`writer.go`](../../pkg/gather/writer.go) — assembly, deterministic sort, and
  the JSONL writer.

## Regenerating

Re-run the command to refresh the dataset. A full run fetches ~2,800
repositories in ~3 minutes and is safe to repeat; output is deterministic, so
re-running with no upstream changes produces an identical file.
