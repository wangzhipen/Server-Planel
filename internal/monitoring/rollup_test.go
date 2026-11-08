package monitoring

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestRollupKeepsHourlyAveragesAndPeaks(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	base := time.Unix(1_800_000_000/3600*3600, 0)
	rollup := NewRollup(database)
	rollup.now = func() time.Time { return base }
	ctx := context.Background()
	add := func(r *Rollup, at time.Time, cpu float64) {
		t.Helper()
		sample := Sample{CapturedAt: at}
		sample.CPU.Usage = cpu
		if err := r.Add(ctx, "h1", sample); err != nil {
			t.Fatal(err)
		}
	}
	add(rollup, base, 10)
	add(rollup, base.Add(10*time.Minute), 30)
	// The open hour is visible before it is written.
	series, err := rollup.Series(ctx, "h1", base, base.Add(time.Hour), 3600)
	if err != nil || len(series[0].Points) != 1 || series[0].Points[0][1] != 20 || series[0].Points[0][2] != 30 {
		t.Fatalf("open hour = %+v, %v", series, err)
	}
	// A restart mid-hour: the new process adds to what the old one wrote.
	add(rollup, base.Add(time.Hour), 50)
	restarted := NewRollup(database)
	add(restarted, base.Add(10*time.Second), 60)
	add(restarted, base.Add(2*time.Hour), 0)
	series, err = restarted.Series(ctx, "h1", base, base.Add(3*time.Hour), 3600)
	if err != nil {
		t.Fatal(err)
	}
	cpu := series[0].Points
	if len(cpu) != 2 || cpu[0][0] != float64(base.Unix()) || cpu[0][1] != 33.33 || cpu[0][2] != 60 || cpu[1][1] != 0 {
		t.Fatalf("cpu = %v", cpu)
	}
	// Days add up hours, weighted by their samples.
	daily, _ := restarted.Series(ctx, "h1", base.Add(-24*time.Hour), base.Add(3*time.Hour), 86400)
	if len(daily[0].Points) == 0 {
		t.Fatalf("daily = %v", daily[0].Points)
	}
}
