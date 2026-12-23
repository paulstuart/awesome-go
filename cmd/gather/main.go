// Command gather builds an offline, searchable dataset of every project in the
// awesome-go README. It reuses pkg/catalog for README parsing, fetches live
// GitHub metrics via batched GraphQL, computes a vitality score, and writes a
// deterministic dataset: projects.jsonl (what each project is) and metrics.tsv
// (the numbers that change on every run), joined on url.
//
// It is an opt-in utility, fully isolated from the static-site build and CI. It
// never modifies README.md and reads GITHUB_TOKEN from the environment.
//
// Usage:
//
//	GITHUB_TOKEN=ghp_xxx go run ./cmd/gather
//	go run ./cmd/gather -readme README.md -out projects.jsonl -metrics metrics.tsv -batch 50
//	go run ./cmd/gather -dry-run   # parse + report only: no network, no write
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/avelino/awesome-go/pkg/catalog"
	"github.com/avelino/awesome-go/pkg/gather"
)

func main() {
	readmePath := flag.String("readme", "README.md", "path to the awesome-go README")
	outPath := flag.String("out", "projects.jsonl", "path to write the project catalog (JSON Lines)")
	metricsPath := flag.String("metrics", "metrics.tsv", "path to write the project metrics (tab-separated, keyed by url)")
	batchSize := flag.Int("batch", gather.DefaultBatchSize, "repositories per GraphQL request")
	dryRun := flag.Bool("dry-run", false, "parse and report only; skip all network calls and leave the dataset unwritten")
	enrich := flag.Bool("enrich", false, "also fetch adoption signals: OpenSSF Scorecard (deps.dev) + dependent counts (ecosyste.ms)")
	importsPath := flag.String("imports", "", "path to a deps.dev import-counts file (module,count) to add imported_by; see cmd/gather/imports.sql")
	flag.Parse()

	if err := run(*readmePath, *outPath, *metricsPath, *batchSize, *dryRun, *enrich, *importsPath); err != nil {
		log.Fatalf("gather: %v", err)
	}
}

func run(readmePath, outPath, metricsPath string, batchSize int, dryRun, enrich bool, importsPath string) error {
	_, projects, err := catalog.LoadFromReadme(readmePath)
	if err != nil {
		return fmt.Errorf("load catalog: %w", err)
	}

	gh, other := countHosts(projects)
	log.Printf("parsed %d projects (%d github, %d other) from %s", len(projects), gh, other, readmePath)

	var imports gather.ImportCounts
	if importsPath != "" {
		imports, err = gather.LoadImportCounts(importsPath)
		if err != nil {
			return fmt.Errorf("load imports: %w", err)
		}
		log.Printf("loaded import counts for %d modules from %s", len(imports), importsPath)
	}

	// Report and stop: a dry run must not touch the dataset. Assembling records from
	// an empty metrics map and writing them would silently replace a fully
	// enriched dataset (~10 minutes of network) with metric-less placeholders.
	if dryRun {
		log.Printf("dry-run: skipping GitHub fetch; %s and %s left untouched", outPath, metricsPath)
		return nil
	}

	token := os.Getenv("GITHUB_TOKEN")
	fetcher := gather.NewFetcher(token)
	fetcher.BatchSize = batchSize

	// Generous budget: the fetch is ~8 min, and transient-error backoffs can
	// add several more, so keep headroom rather than aborting a slow run.
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Minute)
	defer cancel()

	log.Printf("fetching GitHub metrics in batches of %d ...", batchSize)
	metrics, fetchErrs := fetcher.FetchAll(ctx, projects)
	// Abort (don't write a truncated dataset) if the run was cancelled or
	// nothing came back; otherwise tolerate a few skipped repos.
	if ctx.Err() != nil {
		return fmt.Errorf("fetch metrics aborted: %w", ctx.Err())
	}
	if len(metrics) == 0 {
		return fmt.Errorf("fetch metrics: no repositories fetched (%d errors, first: %v)", len(fetchErrs), firstErr(fetchErrs))
	}
	log.Printf("fetched metrics for %d repositories (%d skipped)", len(metrics), len(fetchErrs))
	for _, e := range fetchErrs {
		log.Printf("  fetch skip: %v", e)
	}

	var adoption map[string]gather.Adoption
	if enrich {
		ectx, ecancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer ecancel()

		log.Printf("enriching with Scorecard (deps.dev) + dependent counts (ecosyste.ms) ...")
		var errs []error
		adoption, errs = gather.NewEnricher().EnrichAll(ectx, projects)
		log.Printf("enriched %d repositories (%d lookups failed)", len(adoption), len(errs))
	}

	enriched := gather.Assemble(projects, metrics, adoption, imports, time.Now().UTC())
	if err := gather.WriteDataset(outPath, metricsPath, enriched); err != nil {
		return fmt.Errorf("write dataset: %w", err)
	}

	log.Printf("wrote %d records to %s and %s", len(enriched), outPath, metricsPath)
	return nil
}

func firstErr(errs []error) error {
	if len(errs) == 0 {
		return nil
	}
	return errs[0]
}

func countHosts(projects []*catalog.Project) (github, other int) {
	for _, p := range projects {
		if p.Host == "github" {
			github++
		} else {
			other++
		}
	}
	return github, other
}
