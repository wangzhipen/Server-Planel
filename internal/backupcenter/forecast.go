package backupcenter

import (
	"context"
	"sort"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// PolicyForecast is what the scheduler is expected to do next for one
// policy and what it will cost: the next run, the expected archive size from
// recent successful runs, the steady-state footprint under its retention and
// whether runs are failing or have been missed.
type PolicyForecast struct {
	PolicyID      string     `json:"policyId"`
	Name          string     `json:"name"`
	StorageID     string     `json:"storageId"`
	Enabled       bool       `json:"enabled"`
	NextRunAt     *time.Time `json:"nextRunAt,omitempty"`
	RunsPerDay    float64    `json:"runsPerDay"`
	ExpectedBytes int64      `json:"expectedBytes"`
	GrowthPercent float64    `json:"growthPercent"`
	CurrentBytes  int64      `json:"currentBytes"`
	SteadyBytes   int64      `json:"steadyBytes"`
	Bounded       bool       `json:"bounded"`
	LastSuccessAt *time.Time `json:"lastSuccessAt,omitempty"`
	LastFailureAt *time.Time `json:"lastFailureAt,omitempty"`
	FailedInRow   int        `json:"failedInRow"`
	// Status: ok, missed (no success within twice the interval), failing,
	// never (no successful run yet), manual, disabled.
	Status string `json:"status"`
}

// StorageForecast projects one storage target: how many bytes the policies
// still add before their retention bounds hold, the unbounded daily growth
// and the number of days until the free space runs out (-1 = does not).
type StorageForecast struct {
	StorageID    string  `json:"storageId"`
	Name         string  `json:"name"`
	FreeBytes    int64   `json:"freeBytes"`
	NeededBytes  int64   `json:"neededBytes"`
	DailyBytes   int64   `json:"dailyBytes"`
	RunwayDays   float64 `json:"runwayDays"`
	NextRunBytes int64   `json:"nextRunBytes"`
	// Status: ok, low (runway under 30 days), full (the next runs or the
	// retention steady state do not fit), unknown (free space unknown).
	Status string `json:"status"`
}

type Forecast struct {
	GeneratedAt time.Time         `json:"generatedAt"`
	Policies    []PolicyForecast  `json:"policies"`
	Storage     []StorageForecast `json:"storage"`
}

// runsPerDay counts scheduler matches over the next week.
func runsPerDay(policy Policy, now time.Time) float64 {
	switch {
	case !policy.Enabled || policy.Schedule == "manual":
		return 0
	case policy.Schedule == "daily":
		return 1
	case policy.Schedule == "weekly":
		return 1.0 / 7
	}
	start := now.UTC().Truncate(time.Minute)
	count := 0
	for minute := 0; minute < 7*24*60; minute++ {
		if PolicyDue(policy, start.Add(time.Duration(minute)*time.Minute)) {
			count++
		}
	}
	return float64(count) / 7
}

// BuildForecast is pure so it can be tested with fixed inputs.
func BuildForecast(policies []Policy, artifacts []Artifact, storage []Storage, now time.Time) Forecast {
	byPolicy := map[string][]Artifact{}
	for _, item := range artifacts {
		if item.PolicyID != "" {
			byPolicy[item.PolicyID] = append(byPolicy[item.PolicyID], item)
		}
	}
	forecast := Forecast{GeneratedAt: now.UTC(), Policies: []PolicyForecast{}, Storage: []StorageForecast{}}
	type storageLoad struct{ needed, daily, next int64 }
	loads := map[string]*storageLoad{}
	for _, policy := range policies {
		items := byPolicy[policy.ID]
		sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
		entry := PolicyForecast{PolicyID: policy.ID, Name: policy.Name, StorageID: policy.StorageID, Enabled: policy.Enabled, NextRunAt: NextPolicyRun(policy, now), RunsPerDay: runsPerDay(policy, now)}
		var sizes []int64
		failedStreak := true
		for _, item := range items {
			switch item.State {
			case ArtifactSucceeded:
				failedStreak = false
				entry.CurrentBytes += item.Size
				if len(sizes) < 5 {
					sizes = append(sizes, item.Size)
				}
				if entry.LastSuccessAt == nil {
					created := item.CreatedAt
					entry.LastSuccessAt = &created
				}
			case ArtifactFailed, ArtifactInterrupted:
				if failedStreak {
					entry.FailedInRow++
				}
				if entry.LastFailureAt == nil {
					created := item.CreatedAt
					entry.LastFailureAt = &created
				}
			}
		}
		if len(sizes) > 0 {
			var total int64
			for _, size := range sizes {
				total += size
			}
			entry.ExpectedBytes = total / int64(len(sizes))
			// Expect the newest size plus the per-run trend over the recent runs.
			if oldest := sizes[len(sizes)-1]; len(sizes) > 1 && oldest > 0 {
				entry.GrowthPercent = float64(sizes[0]-oldest) / float64(oldest) * 100 / float64(len(sizes)-1)
				entry.ExpectedBytes = sizes[0] + (sizes[0]-oldest)/int64(len(sizes)-1)
				if entry.ExpectedBytes < sizes[0] {
					entry.ExpectedBytes = sizes[0]
				}
			}
		}
		keep := 0.0
		if policy.RetentionCount > 0 {
			keep = float64(policy.RetentionCount)
		}
		if policy.MaxAgeDays > 0 && entry.RunsPerDay > 0 {
			if byAge := float64(policy.MaxAgeDays) * entry.RunsPerDay; keep == 0 || byAge < keep {
				keep = byAge
			}
		}
		entry.Bounded = keep > 0
		if entry.Bounded {
			entry.SteadyBytes = int64(keep * float64(entry.ExpectedBytes))
		}
		interval := 0.0
		if entry.RunsPerDay > 0 {
			interval = 24 / entry.RunsPerDay
		}
		switch {
		case !policy.Enabled:
			entry.Status = "disabled"
		case policy.Schedule == "manual":
			entry.Status = "manual"
		case entry.FailedInRow >= 2 || entry.FailedInRow >= 1 && entry.LastSuccessAt == nil:
			entry.Status = "failing"
		case entry.LastSuccessAt == nil && !policy.CreatedAt.IsZero() && now.Sub(policy.CreatedAt).Hours() > 2*interval+1:
			entry.Status = "missed"
		case entry.LastSuccessAt == nil:
			entry.Status = "never"
		case now.Sub(*entry.LastSuccessAt).Hours() > 2*interval+1:
			entry.Status = "missed"
		default:
			entry.Status = "ok"
		}
		if policy.Enabled && policy.StorageID != "" {
			load := loads[policy.StorageID]
			if load == nil {
				load = &storageLoad{}
				loads[policy.StorageID] = load
			}
			load.next += entry.ExpectedBytes
			if entry.Bounded {
				if extra := entry.SteadyBytes - entry.CurrentBytes; extra > 0 {
					load.needed += extra
				}
			} else {
				load.daily += int64(entry.RunsPerDay * float64(entry.ExpectedBytes))
			}
		}
		forecast.Policies = append(forecast.Policies, entry)
	}
	for _, item := range storage {
		entry := StorageForecast{StorageID: item.ID, Name: item.Name, FreeBytes: item.FreeBytes, RunwayDays: -1, Status: "ok"}
		if load := loads[item.ID]; load != nil {
			entry.NeededBytes, entry.DailyBytes, entry.NextRunBytes = load.needed, load.daily, load.next
		}
		switch {
		case item.FreeBytes < 0:
			entry.Status = "unknown"
		case entry.NextRunBytes > item.FreeBytes || entry.NeededBytes > item.FreeBytes:
			entry.Status = "full"
			entry.RunwayDays = 0
		case entry.DailyBytes > 0:
			entry.RunwayDays = float64(item.FreeBytes-entry.NeededBytes) / float64(entry.DailyBytes)
			if entry.RunwayDays < 30 {
				entry.Status = "low"
			}
		}
		forecast.Storage = append(forecast.Storage, entry)
	}
	return forecast
}

func (s *Service) ForecastForActor(ctx context.Context, actor hosts.User, storage []Storage) (Forecast, error) {
	policies, err := s.ListPoliciesForActor(ctx, actor)
	if err != nil {
		return Forecast{}, err
	}
	artifacts, err := s.ListArtifactsForActor(ctx, actor, ArtifactFilter{Limit: -1})
	if err != nil {
		return Forecast{}, err
	}
	return BuildForecast(policies, artifacts, storage, s.now()), nil
}
