# gather

`gather` builds an offline, searchable dataset of every project listed in the
awesome-go `README.md`. It enriches each entry with live GitHub metrics and a
computed **vitality** score, then writes a deterministic
[`projects.jsonl`](../../projects.jsonl) and [`metrics.tsv`](../../metrics.tsv)
at the repository root.

It is an **opt-in** utility: the static-site build and CI never run it, and it
never modifies `README.md`. The site build only reads the committed
dataset, to render the [observatory dashboard](#dashboard).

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

| Flag       | Default          | Description                                                        |
| ---------- | ---------------- | ----------------------------------------------------------------- |
| `-readme`  | `README.md`      | Path to the awesome-go README.                                    |
| `-out`     | `projects.jsonl` | Path to write the project catalog (JSON Lines).                   |
| `-metrics` | `metrics.tsv`    | Path to write the project metrics (tab-separated).                |
| `-batch`   | `50`             | Repositories per GraphQL request.                                 |
| `-dry-run` | `false`          | Parse and report only; skip the network.                          |
| `-enrich`  | `false`          | Also fetch adoption signals (imported-by + Scorecard) — see below. |

## Output schema

The dataset is two files, joined on `url` and sorted by it:

- `projects.jsonl` says what each project is, one JSON object per line. It holds
  the fields from `name` to `repo`, plus `license`, `archived`, `is_fork`, and
  `created_at`.
- `metrics.tsv` holds every other field, one tab-separated row per project, with
  a header row.

A refresh changes the metrics of nearly every project, so keeping them apart
leaves the `projects.jsonl` diff showing only real changes to the list, and TSV
keeps the churning part small because it does not repeat field names. Commit
both files together, and do **not** commit a compressed variant: git already
deltas plain text cheaply.

| Field            | Type    | Notes                                                  |
| ---------------- | ------- | ------------------------------------------------------ |
| `name`           | string  | Link title from the README.                            |
| `url`            | string  | Project URL as listed.                                 |
| `description`    | string  | README description, with the leading name stripped.    |
| `category`       | string  | The most specific category the project appears under.  |
| `category_slug`  | string  | Slugified category.                                    |
| `host`           | string  | `github` or `gitlab`.                                  |
| `owner` / `repo` | string  | Parsed from the URL.                                   |
| `metrics_ok`       | bool   | `true` when live metrics were fetched (GitHub only).   |
| `stars`            | int    | Stargazer count.                                       |
| `forks`            | int    | Fork count.                                            |
| `open_issues`      | int    | Open issues.                                           |
| `closed_issues`    | int    | Closed issues.                                         |
| `open_prs`         | int    | Open pull requests.                                    |
| `merged_prs`       | int    | Merged pull requests.                                  |
| `closed_prs`       | int    | Closed-unmerged pull requests.                         |
| `commits_90d`      | int    | Commits on the default branch in the last ~90 days.    |
| `releases`         | int    | Total published releases.                              |
| `last_release_at`  | string | RFC 3339 timestamp of the most recent release.         |
| `license`          | string | SPDX id (e.g. `MIT`), when known.                      |
| `archived`         | bool   | Whether the repo is archived.                          |
| `is_fork`          | bool   | Whether the repo is a fork.                            |
| `created_at`       | string | RFC 3339 repo creation timestamp.                      |
| `last_pushed_at`   | string | RFC 3339 timestamp of the last push.                   |
| `issue_resolution` | float  | `closed / (open + closed)` issues; `1.0` if none.      |
| `pr_merge_rate`    | float  | `merged / (merged + closed-unmerged)` PRs; `1.0` if none. |
| `vitality_score`   | float  | 0–100 blended health score (see below).                |
| `adoption_ok`      | bool   | `true` when the `-enrich` pass populated the Scorecard fields. |
| `scorecard_score`  | float  | OpenSSF Scorecard overall, 0–10; `-1` if none.         |
| `scorecard_maintained` | float | Scorecard "Maintained" check, 0–10; `-1` if none.    |
| `imported_by`      | int    | Distinct packages depending on this module (ecosyste.ms via `-enrich`, or deps.dev via `-imports`); `-1` if not computed. |
| `dependent_repos`  | int    | Distinct repositories depending on this module (ecosyste.ms via `-enrich`); `-1` if not computed. |

Non-GitHub projects (GitLab links) and repositories GitHub returns as `null`
(renamed, deleted, or private) keep `metrics_ok: false` with zero-valued
metrics; they are still present in the dataset with their catalog fields.

### Querying

Each file works on its own with everyday tools:

```sh
# what exists for "queue"?
grep -i queue projects.jsonl | jq '{name, category, url}'

# one project's metrics, a line per field
awk -F'\t' 'NR==1 {split($0, h)} $1 ~ /stretchr\/testify$/ {for (i in h) print h[i], $i}' metrics.tsv
```

To filter on both, join them with `sqlite3`. Imported columns are text, so add
`+` to compare or sort them as numbers:

```sh
# every actively-maintained MIT-licensed project, most vital first
sqlite3 -cmd '.mode tabs' -cmd '.import metrics.tsv metrics' -cmd '.mode box' :memory: "
  WITH projects AS (
    SELECT value ->> 'url' AS url, value ->> 'name' AS name, value ->> 'license' AS license
    FROM json_each('[' || rtrim(replace(readfile('projects.jsonl'), char(10), ','), ',') || ']')
  )
  SELECT name, stars, vitality_score, url FROM projects JOIN metrics USING (url)
  WHERE license = 'MIT' AND +vitality_score > 80
  ORDER BY +vitality_score DESC LIMIT 20"
```

### Dashboard

The site build renders the dataset as a self-contained page (charts plus a
searchable, sortable table) via [`pkg/observatory`](../../pkg/observatory). It
needs no server; open the file directly or host it anywhere static.

```sh
AWESOME_SKIP_FETCH=1 go run .     # skip the site's own per-repo API calls
open out/observatory/index.html
```

## Vitality score

A transparent 0–100 "worth depending on" score. Repositories that are archived,
disabled, or empty always score 0.

The four base components (weights sum to 100 for a GitHub-only run):

| Component   | Weight | Definition                                                                 |
| ----------- | ------ | -------------------------------------------------------------------------- |
| Activity    | 40     | `max` of (commits in the last ~90 days, log-scaled) and (push recency, linear decay to 0 at ~2 years). |
| Popularity  | 25     | `log10(stars)` normalized so ~50k stars saturates to 1.0.                  |
| Momentum    | 10     | `log10(stars / year since creation)`, so young fast-growers aren't buried under old giants; ~5k stars/year saturates. |
| Maintenance | 25     | Blend of issue-resolution ratio (0.4), PR merge rate (0.3), and an open-issue backlog penalty (0.3). |

When `-enrich` adoption data is present, `imported_by` adds a bonus **on top**
of the base score that fills the remaining headroom toward 100:
`bonus * (1 - base/100)`, where `bonus` is up to **18** (`log10(imported_by)`
normalized so ~50k dependents saturate). So a low/mid-scoring but heavily-used
library gets close to the full lift, while an already-strong project tapers to
near zero — adoption never pushes past 100, and there is no hard pile-up at the
ceiling. Adoption only ever *lifts*: apps and tools that legitimately have few
importers keep their base score, and with no adoption data (or `0`) the score is
exactly the GitHub-only four-component blend.

(An earlier revision made adoption a redistributive fifth weight and added a
Scorecard-"Maintained" damper; both were dropped — the reweight deflated the
majority of projects, and the damper penalized stable, quiet libraries on a
noisy 90-day-activity signal.)

Deliberate choices: **activity** takes the *max* of commit throughput and push
recency, so a burst of recent work or steady pushes both count, and commit
volume resists single-commit gaming that `pushed_at` alone is prone to. Each
**maintenance** sub-signal defaults to `1.0` when there is nothing to judge
(e.g. a small library with no issues), and the backlog term divides open issues
by `stars + 50` so popular projects aren't penalized for attracting more
reports. The formula lives in [`vitality.go`](../../pkg/gather/vitality.go) and
is unit-tested.

## Adoption enrichment (`-enrich`)

The default run uses only GitHub. Passing `-enrich` layers in two free,
unauthenticated adoption signals, fetched concurrently and best-effort (a lookup
failure leaves that record's field unset rather than failing the run):

- **OpenSSF Scorecard** (`scorecard_score`, `scorecard_maintained`) from the
  [deps.dev](https://deps.dev) project API — a rigorous, independent signal for
  whether a project is maintained and follows security best practices. Values
  are `-1` when deps.dev has no Scorecard (kept distinct from a genuine `0`);
  most small libraries simply have none computed.
- **Dependent counts** (`imported_by`, `dependent_repos`) from
  [ecosyste.ms](https://ecosyste.ms) — how many packages / repositories depend
  on the module. Go dependencies are module-level, so these aggregate correctly
  across a module's sub-packages, unlike scraping pkg.go.dev's per-import-path
  "Imported By" (which undercounts e.g. `stretchr/testify`, used as
  `testify/assert`). ecosyste.ms is donation-funded FOSS infrastructure, so
  `gather` is a polite client (modest concurrency, identifying User-Agent).

## Import counts override (`-imports`)

`imported_by` comes from ecosyste.ms by default (above). If you would rather
source it from the deps.dev **BigQuery public dataset** — for instance to apply
your own definition of a dependent — compute it once and pass the file; it
overrides the ecosyste.ms value:

```sh
# needs a GCP billing project; check cost first (Dependencies is a large table)
gcloud auth login && gcloud config set project YOUR_BILLING_PROJECT
bq query --use_legacy_sql=false --dry_run < cmd/gather/imports.sql
bq query --use_legacy_sql=false --format=csv --max_rows=10000000 \
  < cmd/gather/imports.sql > imports.csv

GITHUB_TOKEN=$(gh auth token) go run ./cmd/gather -enrich -imports imports.csv
```

The query and its schema/cost caveats live in [`imports.sql`](imports.sql).
Without either source, `imported_by` is `-1` (not computed), distinct from `0`.

## Design

`gather` reuses [`pkg/catalog`](../../pkg/catalog) — the same goquery + markdown
pipeline the static site uses — for README parsing, so it does not duplicate
link/category extraction. On top of that it adds:

- [`github.go`](../../pkg/gather/github.go) — batched GitHub GraphQL fetching
  (aliased `r0..rN` per request).
- [`vitality.go`](../../pkg/gather/vitality.go) — the scoring above.
- [`adoption.go`](../../pkg/gather/adoption.go) — the opt-in adoption enrichment
  (deps.dev OpenSSF Scorecard + ecosyste.ms dependent counts), fetched
  concurrently.
- [`imports.go`](../../pkg/gather/imports.go) — loads precomputed deps.dev
  import counts (see [`imports.sql`](imports.sql)) for the `-imports` override.
- [`writer.go`](../../pkg/gather/writer.go) — assembly and deterministic sort.
- [`dataset.go`](../../pkg/gather/dataset.go) — reads and writes the two dataset
  files.

## Regenerating

Re-run the command to refresh the dataset. A full run fetches ~2,800
repositories in ~7 minutes and is safe to repeat; output is deterministic
(apart from the metric values themselves), so re-running produces a file that
differs only where upstream metrics changed.
