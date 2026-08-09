package gather

import (
	"testing"
	"time"
)

var vitNow = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func rfc(daysAgo int) string {
	return vitNow.AddDate(0, 0, -daysAgo).Format(time.RFC3339)
}

// repo builds a RepositoryData for scoring tests.
func repo(stars, pushDays, commits90, createdDays int) RepositoryData {
	r := RepositoryData{
		StargazerCount: stars,
		PushedAt:       rfc(pushDays),
		CreatedAt:      rfc(createdDays),
	}
	if commits90 > 0 {
		r.DefaultBranchRef = &struct {
			Target struct {
				History Count `json:"history"`
			} `json:"target"`
		}{}
		r.DefaultBranchRef.Target.History.TotalCount = commits90
	}
	return r
}

func TestVitality(t *testing.T) {
	tests := []struct {
		name             string
		repo             RepositoryData
		wantMin, wantMax float64
	}{
		{"archived is zero", func() RepositoryData { r := repo(90000, 0, 500, 3650); r.IsArchived = true; return r }(), 0, 0},
		{"disabled is zero", func() RepositoryData { r := repo(90000, 0, 500, 3650); r.IsDisabled = true; return r }(), 0, 0},
		{"empty is zero", func() RepositoryData { r := repo(90000, 0, 500, 3650); r.IsEmpty = true; return r }(), 0, 0},
		{"fresh popular active scores high", repo(60000, 1, 200, 3650), 95, 100},
		{"stale unpopular dead scores low", repo(3, 1000, 0, 3650), 15, 35},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Vitality(tt.repo, vitNow)
			if got < tt.wantMin || got > tt.wantMax {
				t.Errorf("Vitality() = %v, want within [%v, %v]", got, tt.wantMin, tt.wantMax)
			}
			if got < 0 || got > 100 {
				t.Errorf("Vitality() = %v, out of [0,100] bounds", got)
			}
		})
	}
}

func TestActivityBeatsPushRecency(t *testing.T) {
	// A repo with recent commit throughput should out-score an otherwise
	// identical repo whose only signal is a single stale push.
	active := repo(100, 200, 120, 1000) // pushed long ago but 120 commits in window
	idle := repo(100, 200, 0, 1000)     // same, no recent commits
	if Vitality(active, vitNow) <= Vitality(idle, vitNow) {
		t.Errorf("recent commits should raise the score: active=%v idle=%v",
			Vitality(active, vitNow), Vitality(idle, vitNow))
	}
}

func TestMaintenanceSignals(t *testing.T) {
	r := RepositoryData{
		OpenIssues: Count{TotalCount: 10}, ClosedIssues: Count{TotalCount: 90},
		MergedPRs: Count{TotalCount: 80}, ClosedPRs: Count{TotalCount: 20},
	}
	if got := IssueResolution(r); got != 0.9 {
		t.Errorf("IssueResolution = %v, want 0.9", got)
	}
	if got := PRMergeRate(r); got != 0.8 {
		t.Errorf("PRMergeRate = %v, want 0.8", got)
	}
	// No issues/PRs at all defaults both to 1.0 (nothing to hold against it).
	empty := RepositoryData{}
	if IssueResolution(empty) != 1 || PRMergeRate(empty) != 1 {
		t.Errorf("empty repo should default resolution/merge to 1.0")
	}
}

func TestMomentumFavorsYoungFastGrowers(t *testing.T) {
	young := repo(5000, 5, 10, 365)  // 5k stars in 1 year
	old := repo(5000, 5, 10, 365*10) // 5k stars over 10 years
	if momentumScore(young.StargazerCount, young.CreatedAt, vitNow) <=
		momentumScore(old.StargazerCount, old.CreatedAt, vitNow) {
		t.Errorf("younger fast-growing repo should have higher momentum")
	}
}
