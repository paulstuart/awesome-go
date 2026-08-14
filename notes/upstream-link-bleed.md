# Upstream: sub-category link bleed

Parked material for the good-faith upstream attempt. Nothing here has been sent.
Drafted 2026-08-14.

## Current status

- [x] Fix + regression test committed on branch `fix-subcategory-link-bleed`
      (2 commits off `main`, 3 files, no gather tooling, no dataset)
- [x] Impact measured against the real README
- [x] Upstream policy and CI read directly from the repo (see below)
- [ ] Bug issue filed
- [ ] PR opened, referencing the issue
- [ ] Branch pushed to `origin` (currently local only — see "Durability")

## The defect

`extractCategory` collected a heading's link lists with `NextUntil("h2")`. Any
section followed by sub-sections therefore absorbed their lists too: an `h2`
swallows every `h3` beneath it, and each `h3` swallows the lists of the `h3`s
after it. Projects render on category pages they do not belong to.

Fix is the sibling bound: `NextUntil("h1, h2, h3, h4, h5, h6")` in
`pkg/catalog/catalog.go`.

## Measured impact

Against the current README, reverting only the bound inside the extracted
parser:

| bound | categories | project entries | unique | duplication |
|---|---|---|---|---|
| `h2` only (old) | 146 | 5,543 | 2,786 | 1,010 projects duplicated, 2,757 extra entries |
| `h1`–`h6` (fixed) | 134 | 2,786 | 2,786 | none |

The bug roughly doubles the catalog. The 12 extra categories exist only because
sections with no links of their own inherited the following section's list, so
they stopped being skipped as empty.

Method caveat: this reverts the bound *within* the extracted parser. It isolates
the defect cleanly but is not a byte-for-byte replay of the pre-extraction
`main.go`.

## What upstream's own repo actually says

Checked directly rather than assumed, and it corrects two things I had believed.

### The CI premise in TODO.md was wrong

`.github/workflows/pr-quality-check.yaml:24` *skips* the package quality gate
when `README.md` is absent from the diff, posting "this PR does not modify
`README.md`, so package quality checks do not apply." Code-only PRs are an
anticipated case, not a blocked one.

`.github/workflows/tests.yaml:22` runs exactly `go test main_test.go main.go`.
That command compiles and passes identically on `fix-subcategory-link-bleed` and
on `main` — the extraction does not break it.

### CI is already red on main, independent of this work

`TestAlpha` fails on `main` at the Security category (`acme-proxy` vs
`acmetool` ordering). The fix branch fails the same single test the same way, so
it is CI-neutral. Worth mentioning in the PR so it is not mistaken for
regression.

### There is no hard issue-first rule, but issues are where decisions happen

`CONTRIBUTING.md:244`: "The official group of maintainers has the final decision
on what PRs are accepted. Discussions are made openly in issues. Decisions are
made by consensus." Line 236 invites issues for "anything that could be
improved."

So: not a stated gate, but consensus forms in issues, and a cold code PR has no
venue. Filing the bug issue first is the right move.

The sharper problem is that `.github/PULL_REQUEST_TEMPLATE.md` is *entirely*
package-addition oriented — forge link, pkg.go.dev, goreportcard, coverage,
"this PR adds/removes/changes only one package." There is no code-contribution
path in it. A code PR arrives wearing a template where every box is irrelevant,
which is exactly the kind of thing that gets skimmed and closed. Linking a real
bug issue is what gives it a frame.

Note also `CONTRIBUTING.md:231`: maintainers wait 15 days for interaction, then
close. That is the clock to expect.

### Existing discussion is the wrong venue for this

Discussion #6564 sits in *Ideas* and is framed around the gather tooling and
dataset proposal — 0 replies as of 2026-08-10. `.github/ISSUE_TEMPLATE/config.yml`
routes feature requests to Discussions and keeps Issues for bugs
(`bug.yml` is the only issue template).

This is a bug, not an idea. It belongs in Issues, filed separately from #6564,
and should not be bundled with the tooling pitch — the tooling needs buy-in, the
bug fix does not.

## Draft: bug issue

Title: `Category pages list projects from other categories (sub-category link bleed)`

Body:

> **What happened**
>
> Category pages on the generated site list projects that belong to other
> categories. Any category followed by sub-categories also shows every project
> from those sub-categories, and each sub-category shows the projects of the
> sub-categories after it.
>
> For example, Database displays the entries from Database Drivers, SQL Query
> Builders, and every other sub-section beneath it, rather than only its own.
>
> **Cause**
>
> In the README parsing, a heading's link lists are gathered with
> `NextUntil("h2")`. That bound only stops at `h2`, so an `h2` absorbs all the
> `h3` lists beneath it and each `h3` absorbs the lists that follow it.
>
> **Scale**
>
> Parsing the current README produces 5,543 project entries for 2,786 unique
> projects — 1,010 projects duplicated into ancestor and sibling categories,
> 2,757 spurious entries. 12 categories exist only because they inherited a
> following section's list.
>
> **Fix**
>
> Bounding by any heading level (`h1`–`h6`) resolves it: 2,786 entries, 2,786
> unique, zero duplication. I have a branch with the fix and a regression test
> and am happy to open a PR if that's welcome.

## Draft: pull request

Title: `Fix sub-category link bleed in README parsing`

Body:

> Fixes #<issue>.
>
> Category pages currently list projects that belong to other categories. A
> heading's link lists are collected with `NextUntil("h2")`, so any section
> followed by sub-sections absorbs their lists too — an `h2` swallows every `h3`
> beneath it, and each `h3` swallows the ones after it.
>
> Against the current README this yields 5,543 project entries for 2,786 unique
> projects: 1,010 projects duplicated into ancestor and sibling categories, plus
> 12 categories that only exist because they inherited a following section's
> list.
>
> Bounding by any heading level (`h1`–`h6`) fixes it. The parsing is also
> extracted into `pkg/catalog` so it can be tested directly; `main.go` keeps the
> same behavior and the site build is unchanged.
>
> `go test main_test.go main.go` compiles and behaves the same as on `main`. The
> `TestAlpha` Security-ordering failure it reports is pre-existing on `main` and
> unrelated to this change.
>
> The note in the PR template about changing only one package does not apply —
> this is a code fix, not a package listing change.

Fallback if the extraction is unwelcome: offer the one-line bound change against
`main.go` alone, no `pkg/catalog`, no test. Smaller diff, easier yes, but leaves
the parsing untestable.

## If there is no response

Per CONTRIBUTING the PR gets closed after 15 days of no interaction. Discussion
#6564 has already been quiet since 2026-08-10.

Good-faith effort is then complete and documented here. Move forward with the
fork as the version to promote: the dataset, vitality scoring, and the
observatory dashboard are the differentiators, and none of them need upstream
consent.

## Durability

`fix-subcategory-link-bleed` exists **only on this machine**. Pushing it to
`origin` (the fork) is just a backup and opens nothing — worth doing before
relying on it.

This `notes/` directory is committed on `complete-vitality` so it survives and
backs up with the fork, and it is not on the fix branch, so it can never leak
into an upstream PR diff. `TODO.md` stays local-only via `.git/info/exclude`.
