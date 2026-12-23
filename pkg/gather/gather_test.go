package gather

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/avelino/awesome-go/pkg/catalog"
)

func TestBuildQuery(t *testing.T) {
	chunk := []*catalog.Project{
		{Owner: "avelino", Repo: "awesome-go"},
		{Owner: "with\"quote", Repo: "odd-name"},
	}
	query, aliasToKey := buildQuery(chunk, "2025-01-01T00:00:00Z")

	if len(aliasToKey) != 2 {
		t.Fatalf("expected 2 aliases, got %d", len(aliasToKey))
	}
	if aliasToKey["r0"] != "avelino/awesome-go" {
		t.Errorf("r0 => %q, want avelino/awesome-go", aliasToKey["r0"])
	}
	if !strings.Contains(query, `r0: repository(owner: "avelino", name: "awesome-go")`) {
		t.Errorf("query missing expected r0 selector:\n%s", query)
	}
	// The odd owner name must be quoted/escaped, not injected raw.
	if !strings.Contains(query, `"with\"quote"`) {
		t.Errorf("query did not escape owner quote:\n%s", query)
	}
}

func TestAssembleMergesMetrics(t *testing.T) {
	projects := []*catalog.Project{
		{Title: "awesome-go", URL: "https://github.com/avelino/awesome-go", Host: "github", Owner: "avelino", Repo: "awesome-go", CategoryTitle: "Meta", Description: "awesome-go - A curated list."},
		{Title: "onlygitlab", URL: "https://gitlab.com/x/y", Host: "gitlab", Owner: "x", Repo: "y", CategoryTitle: "Meta"},
	}
	metrics := map[string]RepositoryData{
		"avelino/awesome-go": {
			StargazerCount: 1000, ForkCount: 200, PushedAt: time.Now().Format(time.RFC3339),
			OpenIssues: Count{TotalCount: 5}, ClosedIssues: Count{TotalCount: 45},
			OpenPRs: Count{TotalCount: 2}, MergedPRs: Count{TotalCount: 30}, ClosedPRs: Count{TotalCount: 10},
			LicenseInfo: &struct {
				SpdxID string `json:"spdxId"`
				Name   string `json:"name"`
			}{SpdxID: "MIT"},
		},
	}

	out := Assemble(projects, metrics, nil, nil, time.Now())

	if len(out) != 2 {
		t.Fatalf("expected 2 records, got %d", len(out))
	}
	// Sorted by URL: github.com < gitlab.com
	gh := out[0]
	if !gh.MetricsOK || gh.Stars != 1000 || gh.OpenPRs != 2 || gh.License != "MIT" {
		t.Errorf("github metrics not merged: %+v", gh)
	}
	if gh.VitalityScore <= 0 {
		t.Errorf("expected positive vitality, got %v", gh.VitalityScore)
	}
	// Description should have the name prefix stripped.
	if gh.Description != "A curated list." {
		t.Errorf("description not cleaned: %q", gh.Description)
	}

	gl := out[1]
	if gl.MetricsOK {
		t.Errorf("gitlab project should have no metrics, got %+v", gl)
	}
}

func TestParseScorecard(t *testing.T) {
	body := []byte(`{"scorecard":{"overallScore":5.9,"checks":[{"name":"Code-Review","score":8},{"name":"Maintained","score":10}]}}`)
	overall, maintained := parseScorecard(body)
	if overall != 5.9 || maintained != 10 {
		t.Errorf("parseScorecard = (%v,%v), want (5.9,10)", overall, maintained)
	}

	// No checks at all means no scorecard was computed -> both -1, so an
	// unscored project stays distinguishable from a genuine score of 0.
	o2, m2 := parseScorecard([]byte(`{"scorecard":{"overallScore":0,"checks":[]}}`))
	if o2 != -1 || m2 != -1 {
		t.Errorf("empty scorecard should yield (-1,-1), got (%v,%v)", o2, m2)
	}

	// Checks present but no Maintained among them -> maintained -1, overall kept.
	o3, m3 := parseScorecard([]byte(`{"scorecard":{"overallScore":4.0,"checks":[{"name":"License","score":9}]}}`))
	if o3 != 4.0 || m3 != -1 {
		t.Errorf("missing Maintained should yield (4.0,-1), got (%v,%v)", o3, m3)
	}
}

func TestLoadImportCounts(t *testing.T) {
	dir := t.TempDir()
	path := dir + "/imports.csv"
	content := "module,imported_by\n" + // header, skipped
		"github.com/gin-gonic/gin,183243\n" +
		"\n" + // blank, skipped
		"\"github.com/spf13/cobra\",\"195884\"\n" + // quoted
		"github.com/stretchr/testify\t90000\n" // TSV row
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	counts, err := LoadImportCounts(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := map[string]int{
		"github.com/gin-gonic/gin":    183243,
		"github.com/spf13/cobra":      195884,
		"github.com/stretchr/testify": 90000,
	}
	if len(counts) != len(want) {
		t.Fatalf("got %d modules, want %d: %v", len(counts), len(want), counts)
	}
	for m, n := range want {
		if counts[m] != n {
			t.Errorf("%s = %d, want %d", m, counts[m], n)
		}
	}
}

func TestAssembleImportedBy(t *testing.T) {
	projects := []*catalog.Project{
		{Title: "gin", URL: "https://github.com/gin-gonic/gin", Host: "github", Owner: "gin-gonic", Repo: "gin"},
		{Title: "gl", URL: "https://gitlab.com/x/y", Host: "gitlab", Owner: "x", Repo: "y"},
	}

	// Without an imports file, imported_by is -1 (not computed).
	base := Assemble(projects, nil, nil, nil, time.Now())
	for _, r := range base {
		if r.ImportedBy != -1 {
			t.Errorf("%s: imported_by = %d, want -1 (not computed)", r.URL, r.ImportedBy)
		}
	}

	// With an imports file: known module gets its count, others 0, non-GitHub 0.
	imports := ImportCounts{"github.com/gin-gonic/gin": 183243}
	got := Assemble(projects, nil, nil, imports, time.Now())
	byURL := map[string]int{}
	for _, r := range got {
		byURL[r.URL] = r.ImportedBy
	}
	if byURL["https://github.com/gin-gonic/gin"] != 183243 {
		t.Errorf("gin imported_by = %d, want 183243", byURL["https://github.com/gin-gonic/gin"])
	}
	if byURL["https://gitlab.com/x/y"] != 0 {
		t.Errorf("gitlab imported_by = %d, want 0 (computed, no module)", byURL["https://gitlab.com/x/y"])
	}
}

func TestParseDependents(t *testing.T) {
	imp, reps := parseDependents([]byte(`{"dependent_packages_count":146490,"dependent_repos_count":280136}`))
	if imp != 146490 || reps != 280136 {
		t.Errorf("parseDependents = (%d,%d), want (146490,280136)", imp, reps)
	}
	// Null/absent counts yield -1 (unavailable), distinct from a genuine 0.
	imp2, reps2 := parseDependents([]byte(`{"dependent_packages_count":null}`))
	if imp2 != -1 || reps2 != -1 {
		t.Errorf("null counts = (%d,%d), want (-1,-1)", imp2, reps2)
	}
	imp3, _ := parseDependents([]byte(`{"dependent_packages_count":0,"dependent_repos_count":0}`))
	if imp3 != 0 {
		t.Errorf("genuine zero should stay 0, got %d", imp3)
	}
}

func TestModuleForProject(t *testing.T) {
	gh := &catalog.Project{Host: "github", Owner: "gin-gonic", Repo: "gin"}
	if m, ok := moduleForProject(gh); !ok || m != "github.com/gin-gonic/gin" {
		t.Errorf("moduleForProject = (%q,%v), want github.com/gin-gonic/gin,true", m, ok)
	}
	gl := &catalog.Project{Host: "gitlab", Owner: "x", Repo: "y"}
	if _, ok := moduleForProject(gl); ok {
		t.Errorf("gitlab project should not yield a module path")
	}
}

func TestCleanDescription(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{"hashsplit", "hashsplit - Split byte streams into chunks.", "Split byte streams into chunks."},
		{"foo", "foo", ""},
		{"bar", "bar: does a thing", "does a thing"},
		{"baz", "Standalone description.", "Standalone description."},
	}
	for _, c := range cases {
		if got := cleanDescription(c.name, c.raw); got != c.want {
			t.Errorf("cleanDescription(%q,%q) = %q, want %q", c.name, c.raw, got, c.want)
		}
	}
}

func TestJSONLRoundTrip(t *testing.T) {
	want := []EnrichedProject{
		{Name: "a", URL: "https://github.com/x/a", Description: "<b> & c", ScorecardScore: -1, ImportedBy: -1},
		{Name: "b", URL: "https://github.com/x/b", MetricsOK: true, Stars: 3, VitalityScore: 41.5},
	}
	path := filepath.Join(t.TempDir(), "p.jsonl")
	if err := WriteJSONL(path, want); err != nil {
		t.Fatalf("WriteJSONL: %v", err)
	}
	got, err := ReadJSONL(path)
	if err != nil {
		t.Fatalf("ReadJSONL: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}

	if err := os.WriteFile(path, []byte("{\"name\":\"a\"}\n{oops\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadJSONL(path); err == nil {
		t.Error("expected an error for a malformed record")
	}
}
