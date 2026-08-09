package gather

import (
	"math"
	"time"
)

// Vitality weights (sum to 100). A project's score blends how actively it is
// worked on, how widely it is adopted, its growth momentum, and how well its
// issue/PR backlog is kept.
const (
	weightActivity    = 40.0 // recent commit activity + push recency
	weightPopularity  = 25.0 // stargazer count, log-scaled
	weightMomentum    = 10.0 // stars gained per year since creation
	weightMaintenance = 25.0 // issue resolution, PR merge rate, open backlog

	// recencyFloorDays is the push age (days) at which push-recency hits 0.
	recencyFloorDays = 730.0 // ~2 years
	// commitWindowDays is the length of the commit-activity window.
	commitWindowDays = 90.0
	// popularityCeil is the star count at which popularity saturates to 1.
	popularityCeil = 50000.0
	// momentumCeil is the stars/year at which momentum saturates to 1.
	momentumCeil = 5000.0
)

// Vitality computes a 0–100 health score for a repository as of now.
//
// Components (each normalized to [0,1], then weighted):
//
//	activity     max of (commits in the last ~90 days, log-scaled) and
//	             (push recency), so a burst of recent work or steady pushes
//	             both count; commit activity resists single-commit gaming.
//	popularity   log10(stars) normalized so ~50k stars saturates.
//	momentum     log10(stars/year) so young-but-fast projects aren't buried
//	             under old giants; ~5k stars/year saturates.
//	maintenance  blend of issue-resolution ratio, PR merge rate, and an
//	             open-issue backlog penalty relative to adoption.
//
// Repositories that are archived, disabled, or empty score 0 — by definition
// no longer vital.
func Vitality(r RepositoryData, now time.Time) float64 {
	if r.IsArchived || r.IsDisabled || r.IsEmpty {
		return 0
	}

	activity := activityScore(r, now)
	popularity := popularityScore(r.StargazerCount)
	momentum := momentumScore(r.StargazerCount, r.CreatedAt, now)
	maintenance := maintenanceScore(r)

	score := activity*weightActivity +
		popularity*weightPopularity +
		momentum*weightMomentum +
		maintenance*weightMaintenance

	return math.Round(score*10) / 10 // one decimal place
}

// activityScore rewards recent commit throughput, falling back to push recency.
func activityScore(r RepositoryData, now time.Time) float64 {
	commits := clamp01(math.Log10(float64(r.commits90d())+1) / math.Log10(commitWindowDays+1))
	recency := recencyScore(r.PushedAt, now)
	return math.Max(commits, recency)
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

// momentumScore maps stars-per-year since creation to [0,1] on a log scale.
func momentumScore(stars int, createdAt string, now time.Time) float64 {
	if stars <= 0 || createdAt == "" {
		return 0
	}
	t, err := time.Parse(time.RFC3339, createdAt)
	if err != nil {
		return 0
	}
	years := now.Sub(t).Hours() / 24 / 365
	if years < 0.5 {
		years = 0.5 // avoid dividing brand-new repos into huge rates
	}
	perYear := float64(stars) / years
	return clamp01(math.Log10(perYear+1) / math.Log10(momentumCeil))
}

// maintenanceScore blends issue-resolution ratio, PR merge rate, and an
// open-issue backlog penalty. Each sub-signal defaults to 1.0 (healthy) when
// there is no data to judge it by (e.g. a repo with no issues at all).
func maintenanceScore(r RepositoryData) float64 {
	resolution := IssueResolution(r)
	merge := PRMergeRate(r)
	backlog := backlogScore(r.OpenIssues.TotalCount, r.StargazerCount)
	return clamp01(0.4*resolution + 0.3*merge + 0.3*backlog)
}

// IssueResolution is closed / (open + closed) issues; 1.0 when there are none.
func IssueResolution(r RepositoryData) float64 {
	total := r.OpenIssues.TotalCount + r.ClosedIssues.TotalCount
	if total == 0 {
		return 1
	}
	return float64(r.ClosedIssues.TotalCount) / float64(total)
}

// PRMergeRate is merged / (merged + closed-unmerged) PRs; 1.0 when there are
// none. Open PRs are excluded — they are not yet resolved either way.
func PRMergeRate(r RepositoryData) float64 {
	total := r.MergedPRs.TotalCount + r.ClosedPRs.TotalCount
	if total == 0 {
		return 1
	}
	return float64(r.MergedPRs.TotalCount) / float64(total)
}

// backlogScore rewards a small open-issue backlog relative to adoption. The +50
// stars offset keeps low-star projects from being judged too harshly (or too
// leniently) on a single open issue.
func backlogScore(openIssues, stars int) float64 {
	if openIssues <= 0 {
		return 1
	}
	ratio := float64(openIssues) / (float64(stars) + 50)
	return clamp01(1 - ratio)
}

// round3 rounds to three decimal places for stable, compact JSON output.
func round3(v float64) float64 {
	return math.Round(v*1000) / 1000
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
