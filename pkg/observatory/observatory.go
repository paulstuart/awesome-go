// Package observatory renders the projects.jsonl dataset as a single,
// self-contained HTML dashboard: charts plus a searchable, sortable table.
//
// The page embeds its data, so it needs no backend and works from any static
// host or straight from disk.
package observatory

import (
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"sort"

	"github.com/avelino/awesome-go/pkg/gather"
)

//go:embed observatory.tmpl.html
var pageSource string

var page = template.Must(template.New("observatory").Parse(pageSource))

const (
	maxDescription = 150 // runes; the table shows a single truncated line
	topCategories  = 12
	histogramBins  = 10
)

// row is one table entry. Keys are short because they repeat for every project.
type row struct {
	Name        string  `json:"n"`
	URL         string  `json:"u"`
	Description string  `json:"d"`
	Category    string  `json:"c"`
	Stars       int     `json:"st"`
	Vitality    float64 `json:"v"`
	ImportedBy  int     `json:"ib"` // -1 = not computed
	Scorecard   float64 `json:"sc"` // -1 = none
	LastPush    string  `json:"lp"` // YYYY-MM-DD, or "" when unknown
	Archived    bool    `json:"ar"`
	MetricsOK   bool    `json:"mo"`
}

type categoryCount struct {
	Name  string `json:"name"`
	Count int    `json:"n"`
}

type stats struct {
	Total            int     `json:"total"`
	MetricsOK        int     `json:"metrics_ok"`
	VitalityMean     float64 `json:"vit_mean"`
	VitalityMedian   float64 `json:"vit_median"`
	TotalStars       int     `json:"total_stars"`
	HasScorecard     int     `json:"has_scorecard"`
	MostImported     int     `json:"most_imported"`
	MostImportedName string  `json:"most_imported_name"`
	// AsOf is the newest push in the dataset, which dates the snapshot to
	// within hours without storing a timestamp that changes on every run.
	AsOf string `json:"as_of"`
}

type scorecardBands struct {
	Good int `json:"good"` // 7-10
	Fair int `json:"fair"` // 4-7
	Weak int `json:"weak"` // 0-4
	None int `json:"none"`
}

type payload struct {
	Stats      stats              `json:"stats"`
	Histogram  [histogramBins]int `json:"vhist"`
	Categories []categoryCount    `json:"cats"` // every category, largest first
	TopN       int                `json:"top_n"`
	Scorecard  scorecardBands     `json:"scband"`
	Rows       []row              `json:"rows"`
}

// Render writes the dashboard for projects to w.
func Render(w io.Writer, projects []gather.EnrichedProject) error {
	if len(projects) == 0 {
		return errors.New("no projects to render")
	}
	if err := page.Execute(w, summarize(projects)); err != nil {
		return fmt.Errorf("render observatory: %w", err)
	}
	return nil
}

func summarize(projects []gather.EnrichedProject) payload {
	p := payload{TopN: topCategories, Rows: make([]row, 0, len(projects))}
	p.Stats.Total = len(projects)

	counts := make(map[string]int)
	var scores []float64
	var sum float64

	for _, ep := range projects {
		counts[ep.Category]++
		p.Stats.TotalStars += ep.Stars

		// Projects without metrics have a placeholder zero score; leave them
		// out of the vitality figures.
		if ep.MetricsOK {
			scores = append(scores, ep.VitalityScore)
			sum += ep.VitalityScore
			p.Histogram[min(int(ep.VitalityScore/histogramBins), histogramBins-1)]++
		}

		switch s := ep.ScorecardScore; {
		case s < 0:
			p.Scorecard.None++
		case s < 4:
			p.Scorecard.Weak++
		case s < 7:
			p.Scorecard.Fair++
		default:
			p.Scorecard.Good++
		}

		if ep.ImportedBy > p.Stats.MostImported {
			p.Stats.MostImported = ep.ImportedBy
			p.Stats.MostImportedName = ep.Name
		}

		push := day(ep.LastPushedAt)
		p.Stats.AsOf = max(p.Stats.AsOf, push)

		p.Rows = append(p.Rows, row{
			Name:        ep.Name,
			URL:         ep.URL,
			Description: truncate(ep.Description, maxDescription),
			Category:    ep.Category,
			Stars:       ep.Stars,
			Vitality:    ep.VitalityScore,
			ImportedBy:  ep.ImportedBy,
			Scorecard:   ep.ScorecardScore,
			LastPush:    push,
			Archived:    ep.Archived,
			MetricsOK:   ep.MetricsOK,
		})
	}

	p.Stats.MetricsOK = len(scores)
	p.Stats.HasScorecard = p.Stats.Total - p.Scorecard.None
	if len(scores) > 0 {
		p.Stats.VitalityMean = round1(sum / float64(len(scores)))
		p.Stats.VitalityMedian = round1(median(scores))
	}

	for name, n := range counts {
		p.Categories = append(p.Categories, categoryCount{Name: name, Count: n})
	}
	sort.Slice(p.Categories, func(i, j int) bool {
		a, b := p.Categories[i], p.Categories[j]
		if a.Count != b.Count {
			return a.Count > b.Count
		}
		return a.Name < b.Name
	})

	return p
}

// day reduces an RFC 3339 timestamp to its date.
func day(ts string) string {
	if len(ts) < len("2006-01-02") {
		return ""
	}
	return ts[:len("2006-01-02")]
}

func truncate(s string, limit int) string {
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit-1]) + "…"
}

// median sorts v in place. v must not be empty.
func median(v []float64) float64 {
	sort.Float64s(v)
	mid := len(v) / 2
	if len(v)%2 == 1 {
		return v[mid]
	}
	return (v[mid-1] + v[mid]) / 2
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }
