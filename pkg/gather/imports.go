package gather

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ImportCounts maps a Go module path (e.g. "github.com/gin-gonic/gin") to the
// number of distinct modules that depend on it ("imported by").
//
// The data comes from the deps.dev BigQuery public dataset rather than
// pkg.go.dev: Go dependencies are module-level, so counting distinct dependent
// modules avoids the per-package undercount that scraping pkg.go.dev suffers
// (see cmd/gather/imports.sql for the query). gather consumes a precomputed
// file so it stays free of any GCP SDK/auth dependency.
type ImportCounts map[string]int

// LoadImportCounts reads a two-column file of "module<sep>count" produced by the
// deps.dev query. It accepts CSV or TSV, tolerates an optional header row, skips
// blank lines, and ignores surrounding quotes/whitespace. Later duplicate rows
// for a module overwrite earlier ones.
func LoadImportCounts(path string) (ImportCounts, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open imports file: %w", err)
	}
	defer f.Close()

	counts := make(ImportCounts)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}

		module, countStr, ok := splitTwo(line)
		if !ok {
			continue
		}
		module = strings.Trim(strings.TrimSpace(module), `"`)
		countStr = strings.Trim(strings.TrimSpace(countStr), `"`)

		n, err := strconv.Atoi(countStr)
		if err != nil {
			continue // header row or malformed line — skip
		}
		if module == "" {
			continue
		}
		counts[module] = n
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read imports file: %w", err)
	}

	return counts, nil
}

// splitTwo splits a line on the first tab or comma into two fields.
func splitTwo(line string) (a, b string, ok bool) {
	sep := strings.IndexAny(line, "\t,")
	if sep < 0 {
		return "", "", false
	}
	return line[:sep], line[sep+1:], true
}
