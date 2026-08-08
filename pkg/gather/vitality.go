package gather

import (
	"math"
	"time"
)

// Vitality weights (sum to 100). A project's score blends how recently it was
// touched, how widely it is adopted, and how well its issue backlog is kept.
const (
	weightRecency     = 45.0 // how recently the default branch was pushed
	weightPopularity  = 35.0 // stargazer count, log-scaled
	weightMaintenance = 20.0 // open-issue backlog relative to adoption

	// recencyFloorDays is the age (in days) at which recency contributes 0.
	recencyFloorDays = 730.0 // ~2 years
	// popularityCeil is the star count at which popularity saturates to 1.
	popularityCeil = 50000.0
)

// Vitality computes a 0–100 health score for a repository as of now.
//
// The score is intentionally simple and explainable:
//
//	recency     linearly decays from 1.0 (pushed today) to 0.0 at ~2 years,
//	popularity  log10(stars) normalized so ~50k stars saturates to 1.0,
//	maintenance 1.0 with no open issues, decaying as the backlog grows
//	            relative to adoption (stars), so popular projects are not
//	            unfairly penalized for having more reports.
//
// Archived repositories score 0 — they are, by definition, no longer vital.
func Vitality(r RepositoryData, now time.Time) float64 {
	if r.IsArchived {
		return 0
	}

	recency := recencyScore(r.PushedAt, now)
	popularity := popularityScore(r.StargazerCount)
	maintenance := maintenanceScore(r.Issues.TotalCount, r.StargazerCount)

	score := recency*weightRecency +
		popularity*weightPopularity +
		maintenance*weightMaintenance

	return math.Round(score*10) / 10 // one decimal place
}

// recencyScore maps last-push age to [0,1], linearly decaying to 0 at the floor.
func recencyScore(pushedAt string, now time.Time) float64 {
	if pushedAt == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, pushedAt)
	if err != nil {
		return 0
	}
	days := now.Sub(t).Hours() / 24
	if days < 0 {
		days = 0
	}
	return clamp01(1 - days/recencyFloorDays)
}

// popularityScore maps stars to [0,1] on a log scale.
func popularityScore(stars int) float64 {
	if stars <= 0 {
		return 0
	}
	return clamp01(math.Log10(float64(stars)+1) / math.Log10(popularityCeil))
}

// maintenanceScore rewards a small open-issue backlog relative to adoption.
// The +50 stars offset keeps low-star projects from being judged too harshly
// (or too leniently) on a single open issue.
func maintenanceScore(openIssues, stars int) float64 {
	if openIssues <= 0 {
		return 1
	}
	ratio := float64(openIssues) / (float64(stars) + 50)
	return clamp01(1 - ratio)
}

func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
