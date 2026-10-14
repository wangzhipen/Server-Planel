package backupcenter

import (
	"testing"
	"time"
)

func TestBuildForecastProjectsRunwayAndFlagsMissedRuns(t *testing.T) {
	now := time.Date(2026, 10, 14, 12, 0, 0, 0, time.UTC)
	const mb = int64(1 << 20)
	policies := []Policy{
		{ID: "site", Name: "site", StorageID: "local", Schedule: "daily", RetentionCount: 7, Enabled: true, CreatedAt: now.AddDate(0, 0, -30)},
		{ID: "logs", Name: "logs", StorageID: "local", Schedule: "cron", Cron: "0 */6 * * *", Enabled: true, CreatedAt: now.AddDate(0, 0, -30)},
		{ID: "stale", Name: "stale", StorageID: "local", Schedule: "daily", RetentionCount: 3, Enabled: true, CreatedAt: now.AddDate(0, 0, -30)},
		{ID: "broken", Name: "broken", StorageID: "local", Schedule: "daily", RetentionCount: 3, Enabled: true, CreatedAt: now.AddDate(0, 0, -30)},
		{ID: "off", Name: "off", StorageID: "local", Schedule: "daily", Enabled: false},
	}
	artifacts := []Artifact{
		{PolicyID: "site", State: ArtifactSucceeded, Size: 100 * mb, CreatedAt: now.Add(-36 * time.Hour)},
		{PolicyID: "site", State: ArtifactSucceeded, Size: 110 * mb, CreatedAt: now.Add(-12 * time.Hour)},
		{PolicyID: "logs", State: ArtifactSucceeded, Size: 10 * mb, CreatedAt: now.Add(-2 * time.Hour)},
		{PolicyID: "stale", State: ArtifactSucceeded, Size: 5 * mb, CreatedAt: now.AddDate(0, 0, -5)},
		{PolicyID: "broken", State: ArtifactSucceeded, Size: 5 * mb, CreatedAt: now.AddDate(0, 0, -3)},
		{PolicyID: "broken", State: ArtifactFailed, CreatedAt: now.AddDate(0, 0, -2)},
		{PolicyID: "broken", State: ArtifactFailed, CreatedAt: now.AddDate(0, 0, -1)},
	}
	storage := []Storage{{ID: "local", Name: "local", FreeBytes: 2000 * mb}}
	forecast := BuildForecast(policies, artifacts, storage, now)
	byID := map[string]PolicyForecast{}
	for _, item := range forecast.Policies {
		byID[item.PolicyID] = item
	}
	site := byID["site"]
	if site.Status != "ok" || site.RunsPerDay != 1 || site.ExpectedBytes != 120*mb || !site.Bounded || site.SteadyBytes != 840*mb || site.NextRunAt == nil || !site.NextRunAt.Equal(time.Date(2026, 10, 15, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("site=%+v", site)
	}
	if logs := byID["logs"]; logs.RunsPerDay != 4 || logs.Bounded || logs.Status != "ok" {
		t.Fatalf("logs=%+v", logs)
	}
	if byID["stale"].Status != "missed" || byID["broken"].Status != "failing" || byID["broken"].FailedInRow != 2 || byID["off"].Status != "disabled" {
		t.Fatalf("statuses=%+v", byID)
	}
	local := forecast.Storage[0]
	// site still grows by 840-210 MB, stale by 10 MB, broken by 10 MB; logs adds 40 MB a day without bound.
	if local.NeededBytes != 650*mb || local.DailyBytes != 40*mb || local.Status != "ok" || local.RunwayDays < 33 || local.RunwayDays > 34 {
		t.Fatalf("storage=%+v", local)
	}
	storage[0].FreeBytes = 600 * mb
	if full := BuildForecast(policies, artifacts, storage, now).Storage[0]; full.Status != "full" {
		t.Fatalf("full=%+v", full)
	}
	storage[0].FreeBytes = 1000 * mb
	if low := BuildForecast(policies, artifacts, storage, now).Storage[0]; low.Status != "low" {
		t.Fatalf("low=%+v", low)
	}
}
