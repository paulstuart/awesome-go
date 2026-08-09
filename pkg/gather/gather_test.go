package gather

import (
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

	out := Assemble(projects, metrics, time.Now())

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
