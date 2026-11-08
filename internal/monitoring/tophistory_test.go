package monitoring

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestTopHistoryRanksAWindow(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Unix(1_800_000_000, 0)
	history := NewTopHistory(database)
	history.now = func() time.Time { return now }
	ctx := context.Background()
	sample := func(at time.Time, processes ...ProcessSample) Sample {
		return Sample{CapturedAt: at, ProcessTop: processes}
	}
	if err := history.RecordSample(ctx, "h1", sample(now, ProcessSample{PID: 1, Name: "nginx", CPU: 10, Memory: 2}, ProcessSample{PID: 2, Name: "php-fpm", CPU: 5, Memory: 4}, ProcessSample{PID: 3, Name: "php-fpm", CPU: 5, Memory: 4})); err != nil {
		t.Fatal(err)
	}
	// A second sample inside the minute is skipped.
	if err := history.RecordSample(ctx, "h1", sample(now.Add(15*time.Second), ProcessSample{PID: 9, Name: "skipped", CPU: 99})); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := history.RecordSample(ctx, "h1", sample(now, ProcessSample{PID: 1, Name: "nginx", CPU: 30, Memory: 2})); err != nil {
		t.Fatal(err)
	}
	if err := history.RecordSample(ctx, "h2", sample(now, ProcessSample{PID: 1, Name: "other", CPU: 80})); err != nil {
		t.Fatal(err)
	}
	ranks, moments, err := history.Rank(ctx, "h1", TopProcess, now.Add(-time.Hour), now, "cpu", 10)
	if err != nil {
		t.Fatal(err)
	}
	if moments != 2 || len(ranks) != 2 {
		t.Fatalf("moments=%d ranks=%+v", moments, ranks)
	}
	if ranks[0].Name != "nginx" || ranks[0].AvgCPU != 20 || ranks[0].MaxCPU != 30 || ranks[0].PeakAt != now.Unix() || ranks[0].Seen != 1 {
		t.Fatalf("nginx = %+v", ranks[0])
	}
	// Two workers in one moment add up, peaks too; absent from the second
	// moment, it averages half.
	if ranks[1].Name != "php-fpm" || ranks[1].AvgCPU != 5 || ranks[1].MaxCPU != 10 || ranks[1].AvgMemory != 4 || ranks[1].MaxMemory != 8 || ranks[1].Seen != 0.5 {
		t.Fatalf("php-fpm = %+v", ranks[1])
	}
	byMemory, _, _ := history.Rank(ctx, "h1", TopProcess, now.Add(-time.Hour), now, "memory", 10)
	if byMemory[0].Name != "php-fpm" {
		t.Fatalf("by memory = %+v", byMemory)
	}
	// Old rows go on the hourly cleanup.
	now = now.Add(8 * 24 * time.Hour)
	if err := history.Record(ctx, "h3", TopContainer, now, []TopEntry{{Name: "web", CPU: 1}}); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := database.QueryRow(`SELECT COUNT(*) FROM monitoring_top`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("rows left = %d, %v", left, err)
	}
}

func TestTopHistoryTrend(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	now := time.Unix(1_800_000_000, 0)
	history := NewTopHistory(database)
	history.now = func() time.Time { return now }
	ctx := context.Background()
	_ = history.Record(ctx, "h1", TopProcess, now, []TopEntry{{Name: "php-fpm", Ident: "2", CPU: 5, Memory: 4}, {Name: "php-fpm", Ident: "3", CPU: 7, Memory: 4}, {Name: "nginx", CPU: 1}})
	_ = history.Record(ctx, "h1", TopProcess, now.Add(time.Minute), []TopEntry{{Name: "php-fpm", Ident: "2", CPU: 9, Memory: 5}})
	_ = history.Record(ctx, "h2", TopProcess, now, []TopEntry{{Name: "php-fpm", CPU: 50}})
	points, err := history.Trend(ctx, "h1", TopProcess, "php-fpm", now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(points) != 2 || points[0].CPU != 12 || points[0].Count != 2 || points[1].Memory != 5 {
		t.Fatalf("%+v", points)
	}
}
