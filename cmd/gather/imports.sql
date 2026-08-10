-- Module-level "imported by" counts for Go modules, from the deps.dev public
-- BigQuery dataset. Produces a two-column (module, imported_by) result that
-- `gather -imports <file>` consumes.
--
-- Why BigQuery instead of pkg.go.dev: Go dependencies are module-level, so
-- counting distinct dependent MODULES gives an accurate figure that does not
-- suffer the per-import-path undercount of scraping pkg.go.dev "Imported By"
-- (e.g. testify used as testify/assert).
--
-- IMPORTANT — verify schema and cost before running:
--   1. Auth:   gcloud auth login && gcloud config set project YOUR_BILLING_PROJECT
--   2. Schema: bq show --schema --format=prettyjson bigquery-public-data:deps_dev_v1.Dependencies
--   3. Cost:   run this file with --dry_run first to see bytes scanned:
--        bq query --use_legacy_sql=false --dry_run < cmd/gather/imports.sql
--      The Dependencies table is large; confirm the estimate is acceptable.
--   4. Run and save as CSV:
--        bq query --use_legacy_sql=false --format=csv --max_rows=10000000 \
--          < cmd/gather/imports.sql > imports.csv
--        go run ./cmd/gather -enrich -imports imports.csv
--
-- ASSUMPTIONS to confirm in step 2 (adjust column names if the schema differs):
--   * table  `Dependencies` with columns System, Name, Version and a nested
--     Dependency RECORD { System, Name, Version }.
--   * we want DIRECT dependents only. deps.dev resolves transitive graphs, so
--     if there is a directness/relation column (e.g. Dependency.Relation =
--     'DIRECT' or a MinimumDepth = 1), filter on it — otherwise this counts
--     any module with a resolved edge to the target (an over-count vs "imports").
--
-- Counting DISTINCT dependent Name dedupes across the dependent's own versions,
-- yielding distinct dependent modules per target.

SELECT
  Dependency.Name AS module,
  COUNT(DISTINCT Name) AS imported_by
FROM `bigquery-public-data.deps_dev_v1.Dependencies`
WHERE System = 'GO'
  -- If a directness column exists, restrict to direct edges here, e.g.:
  --   AND Dependency.Relation = 'DIRECT'
GROUP BY module
HAVING imported_by > 0
