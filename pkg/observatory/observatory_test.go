package observatory

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/avelino/awesome-go/pkg/gather"
)

func sample() []gather.EnrichedProject {
	return []gather.EnrichedProject{
		{Name: "alpha", URL: "https://github.com/a/alpha", Category: "Logging", MetricsOK: true, Stars: 10, VitalityScore: 100, ScorecardScore: 7, ImportedBy: 5, LastPushedAt: "2026-01-02T03:04:05Z"},
		{Name: "beta", URL: "https://github.com/b/beta", Category: "Logging", MetricsOK: true, Stars: 20, VitalityScore: 40, ScorecardScore: 4, ImportedBy: 9, LastPushedAt: "2026-02-03T03:04:05Z"},
		{Name: "gamma", URL: "https://github.com/c/gamma", Category: "Caches", MetricsOK: true, VitalityScore: 0, ScorecardScore: 3.9, ImportedBy: 0, Archived: true},
		{Name: "delta", URL: "https://gitlab.com/d/delta", Category: "Caches", ScorecardScore: -1, ImportedBy: -1},
		{Name: "eps", URL: "https://gitlab.com/e/eps", Category: "Logging", ScorecardScore: -1, ImportedBy: -1},
	}
}

func TestSummarize(t *testing.T) {
	p := summarize(sample())

	wantStats := stats{
		Total: 5, MetricsOK: 3, VitalityMean: 46.7, VitalityMedian: 40,
		TotalStars: 30, HasScorecard: 3, MostImported: 9, MostImportedName: "beta",
		AsOf: "2026-02-03",
	}
	if p.Stats != wantStats {
		t.Errorf("stats:\n got %+v\nwant %+v", p.Stats, wantStats)
	}
	// Projects without metrics stay out of the histogram; 100 lands in the top bin.
	if want := [histogramBins]int{0: 1, 4: 1, 9: 1}; p.Histogram != want {
		t.Errorf("histogram = %v, want %v", p.Histogram, want)
	}
	if want := (scorecardBands{Good: 1, Fair: 1, Weak: 1, None: 2}); p.Scorecard != want {
		t.Errorf("scorecard = %+v, want %+v", p.Scorecard, want)
	}
	if len(p.Categories) != 2 || p.Categories[0] != (categoryCount{"Logging", 3}) {
		t.Errorf("categories = %+v", p.Categories)
	}
}

func TestRenderEmbedsDataSafely(t *testing.T) {
	projects := sample()
	hostile := `</script><script>alert(1)</script> & "q"`
	projects[0].Description = hostile

	var buf bytes.Buffer
	if err := Render(&buf, projects); err != nil {
		t.Fatalf("Render: %v", err)
	}

	doc, err := goquery.NewDocumentFromReader(&buf)
	if err != nil {
		t.Fatalf("parse page: %v", err)
	}
	var got payload
	if err := json.Unmarshal([]byte(doc.Find("script#data").Text()), &got); err != nil {
		t.Fatalf("embedded data is not JSON: %v", err)
	}
	if len(got.Rows) != len(projects) {
		t.Fatalf("got %d rows, want %d", len(got.Rows), len(projects))
	}
	if got.Rows[0].Description != hostile {
		t.Errorf("description did not round-trip: %q", got.Rows[0].Description)
	}
}

func TestRenderEmpty(t *testing.T) {
	if err := Render(&bytes.Buffer{}, nil); err == nil {
		t.Error("expected an error for an empty dataset")
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("short", 10); got != "short" {
		t.Errorf("got %q", got)
	}
	if got := truncate(strings.Repeat("é", 11), 10); got != strings.Repeat("é", 9)+"…" {
		t.Errorf("got %q", got)
	}
}

func TestMedianEven(t *testing.T) {
	if got := median([]float64{4, 1, 3, 2}); got != 2.5 {
		t.Errorf("median = %v, want 2.5", got)
	}
}
