package gather

import (
	"testing"
	"time"
)

func TestVitality(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	rfc := func(daysAgo int) string {
		return now.AddDate(0, 0, -daysAgo).Format(time.RFC3339)
	}

	tests := []struct {
		name    string
		repo    RepositoryData
		wantMin float64
		wantMax float64
	}{
		{
			name:    "archived is always zero",
			repo:    RepositoryData{IsArchived: true, StargazerCount: 90000, PushedAt: rfc(0)},
			wantMin: 0, wantMax: 0,
		},
		{
			name:    "fresh and popular scores high",
			repo:    RepositoryData{StargazerCount: 60000, PushedAt: rfc(1)},
			wantMin: 90, wantMax: 100,
		},
		{
			name:    "stale and unpopular scores low",
			repo:    RepositoryData{StargazerCount: 3, PushedAt: rfc(1000)},
			wantMin: 0, wantMax: 25,
		},
		{
			name: "missing pushedAt drops recency to zero",
			repo: RepositoryData{StargazerCount: 60000, PushedAt: ""},
			// popularity(≈1)*35 + maintenance(1)*20 = ~55, recency 0
			wantMin: 50, wantMax: 56,
		},
		{
			name: "large open-issue backlog reduces maintenance",
			repo: RepositoryData{StargazerCount: 10, PushedAt: rfc(0), Issues: Count{TotalCount: 1000}},
			// maintenance ~0; recency 45 + popularity(small)
			wantMin: 45, wantMax: 55,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Vitality(tt.repo, now)
			if got < tt.wantMin || got > tt.wantMax {
				t.Errorf("Vitality() = %v, want within [%v, %v]", got, tt.wantMin, tt.wantMax)
			}
			if got < 0 || got > 100 {
				t.Errorf("Vitality() = %v, out of [0,100] bounds", got)
			}
		})
	}
}

func TestVitalityMonotonicRecency(t *testing.T) {
	now := time.Now()
	fresh := RepositoryData{StargazerCount: 100, PushedAt: now.AddDate(0, 0, -10).Format(time.RFC3339)}
	stale := RepositoryData{StargazerCount: 100, PushedAt: now.AddDate(0, 0, -500).Format(time.RFC3339)}
	if Vitality(fresh, now) <= Vitality(stale, now) {
		t.Errorf("fresher repo should outscore staler one: fresh=%v stale=%v",
			Vitality(fresh, now), Vitality(stale, now))
	}
}
