package insight

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func series(hours int, value func(int) monitoring.HistoryPoint) []monitoring.HistoryPoint {
	start := time.Date(2026, 10, 20, 0, 0, 0, 0, time.UTC)
	out := []monitoring.HistoryPoint{}
	for hour := 0; hour < hours; hour++ {
		point := value(hour)
		point.CapturedAt = start.Add(time.Duration(hour) * time.Hour)
		out = append(out, point)
	}
	return out
}

func TestDiskForecast(t *testing.T) {
	// 70 % growing 1 point a day: 30 days left.
	points := series(72, func(hour int) monitoring.HistoryPoint {
		return monitoring.HistoryPoint{DiskUsage: monitoring.Metric{Average: 67 + float64(hour)/24}}
	})
	forecast, ok := DiskForecast(points)
	if !ok || forecast.PerDay < 0.99 || forecast.PerDay > 1.01 || forecast.DaysLeft < 29 || forecast.DaysLeft > 31 {
		t.Fatalf("forecast=%+v ok=%v", forecast, ok)
	}
	flat := series(72, func(int) monitoring.HistoryPoint {
		return monitoring.HistoryPoint{DiskUsage: monitoring.Metric{Average: 50}}
	})
	if forecast, ok := DiskForecast(flat); !ok || forecast.DaysLeft != 0 {
		t.Fatalf("a flat disk never fills: %+v", forecast)
	}
	if _, ok := DiskForecast(flat[:6]); ok {
		t.Fatal("too few samples")
	}
}

func TestAnomalies(t *testing.T) {
	points := series(168, func(hour int) monitoring.HistoryPoint {
		return monitoring.HistoryPoint{CPU: monitoring.Metric{Average: 20 + float64(hour%3)}, Memory: monitoring.Metric{Average: 40}, Load: monitoring.Metric{Average: 0.5}}
	})
	if got := Anomalies(points, 2); len(got) != 0 {
		t.Fatalf("normal week: %+v", got)
	}
	points[len(points)-1].CPU.Average = 95
	got := Anomalies(points, 2)
	if len(got) != 1 || got[0].Metric != "cpu" {
		t.Fatalf("spike: %+v", got)
	}
	points[len(points)-1].CPU.Average = 21
	points[len(points)-1].Load.Average = 6
	if got := Anomalies(points, 32); len(got) != 0 {
		t.Fatalf("load 6 on 32 cores flagged: %+v", got)
	}
	if got := Anomalies(points, 0); len(got) != 0 {
		t.Fatalf("load judged without a core count: %+v", got)
	}
	if got := Anomalies(points, 2); len(got) != 1 || got[0].Metric != "load" {
		t.Fatalf("load 6 on 2 cores: %+v", got)
	}
}

func TestAnalyzerFiresAndResolves(t *testing.T) {
	growing := series(72, func(hour int) monitoring.HistoryPoint {
		return monitoring.HistoryPoint{DiskUsage: monitoring.Metric{Average: 92 + float64(hour)/12}}
	})
	signals := []Signal{}
	full := true
	analyzer := &Analyzer{
		Hosts: func(context.Context) []Host { return []Host{{ID: "h1", Name: "web"}} },
		History: func(_ context.Context, _ string, window monitoring.HistoryRange, _ time.Time) ([]monitoring.HistoryPoint, error) {
			if window.Name == "3d" && full {
				return growing, nil
			}
			return nil, nil
		},
		Fire: func(_ context.Context, signal Signal) { signals = append(signals, signal) },
	}
	analyzer.Check(context.Background())
	if len(signals) != 1 || signals[0].Level != "critical" || signals[0].Key != "h1:disk-forecast" {
		t.Fatalf("signals=%+v", signals)
	}
	full = false
	analyzer.Check(context.Background())
	if len(signals) != 2 || !signals[1].Resolved || signals[1].HostID != "h1" {
		t.Fatalf("resolve: %+v", signals)
	}
	if results := analyzer.Results(nil); len(results) != 1 {
		t.Fatalf("results=%+v", results)
	}
}

func TestDiskForecastIgnoresAFinishedBurst(t *testing.T) {
	// 60 % for a day and a half, a jump to 77 % (images pulled), flat since.
	burst := series(72, func(hour int) monitoring.HistoryPoint {
		usage := 60.0
		if hour >= 36 {
			usage = 77
		}
		return monitoring.HistoryPoint{DiskUsage: monitoring.Metric{Average: usage}}
	})
	if forecast, ok := DiskForecast(burst); !ok || forecast.DaysLeft != 0 {
		t.Fatalf("a finished burst forecast a full disk: %+v", forecast)
	}
}

func TestFirstCheckResolvesAlertsLeftOpenByAnEarlierRun(t *testing.T) {
	resolved := []string{}
	analyzer := &Analyzer{
		History: func(context.Context, string, monitoring.HistoryRange, time.Time) ([]monitoring.HistoryPoint, error) {
			return nil, nil
		},
		Hosts: func(context.Context) []Host { return []Host{{ID: "h1", Name: "web03"}} },
		Fire: func(_ context.Context, signal Signal) {
			if signal.Resolved {
				resolved = append(resolved, signal.Key)
			}
		},
		OpenKeys: func(context.Context) []string { return []string{"h1:disk-forecast"} },
	}
	analyzer.Check(context.Background())
	if len(resolved) != 1 || resolved[0] != "h1:disk-forecast" {
		t.Fatalf("resolved %v", resolved)
	}
	analyzer.Check(context.Background())
	if len(resolved) != 1 {
		t.Fatalf("resolved again: %v", resolved)
	}
}

func TestAnomaliesKnowEachHourOfTheDay(t *testing.T) {
	// A nightly job: CPU 85 % every day at 02:00 local time, 20 % otherwise.
	start := time.Date(2026, 10, 20, 0, 0, 0, 0, time.Local)
	points := []monitoring.HistoryPoint{}
	for hour := 0; hour < 24*7; hour++ {
		at := start.Add(time.Duration(hour) * time.Hour)
		cpu := 20.0
		if at.Hour() == 2 {
			cpu = 85
		}
		points = append(points, monitoring.HistoryPoint{CapturedAt: at, CPU: monitoring.Metric{Average: cpu}, Memory: monitoring.Metric{Average: 40}})
	}
	nightly := append(append([]monitoring.HistoryPoint{}, points...), monitoring.HistoryPoint{CapturedAt: start.Add(7*24*time.Hour + 2*time.Hour), CPU: monitoring.Metric{Average: 88}, Memory: monitoring.Metric{Average: 40}})
	if got := Anomalies(nightly, 0); len(got) != 0 {
		t.Fatalf("the nightly job was flagged: %+v", got)
	}
	afternoon := append(append([]monitoring.HistoryPoint{}, points...), monitoring.HistoryPoint{CapturedAt: start.Add(7*24*time.Hour + 14*time.Hour), CPU: monitoring.Metric{Average: 88}, Memory: monitoring.Metric{Average: 40}})
	got := Anomalies(afternoon, 0)
	if len(got) != 1 || got[0].Metric != "cpu" || got[0].HourBaseline == nil || *got[0].HourBaseline != 20 {
		t.Fatalf("88 %% at 14:00: %+v", got)
	}
}

func TestCapacityTellsGrowFromSpare(t *testing.T) {
	filling := series(60, func(index int) monitoring.HistoryPoint {
		return monitoring.HistoryPoint{CPU: monitoring.Metric{Average: 30, Maximum: 60}, Memory: monitoring.Metric{Average: 50, Maximum: 60}, DiskUsage: monitoring.Metric{Average: 60 + float64(index)*0.5}}
	})
	for index := range filling {
		filling[index].CapturedAt = filling[0].CapturedAt.Add(time.Duration(index) * 12 * time.Hour)
	}
	row, ok := CapacityOf(filling)
	if !ok || row.Verdict != "grow" || row.Reasons[0] != "disk" || row.DiskFullDays <= 0 || row.DiskFullDays > 60 {
		t.Fatalf("filling disk: %+v", row)
	}
	idle := series(60, func(int) monitoring.HistoryPoint {
		return monitoring.HistoryPoint{CPU: monitoring.Metric{Average: 3, Maximum: 10}, Memory: monitoring.Metric{Average: 20, Maximum: 25}, DiskUsage: monitoring.Metric{Average: 30}}
	})
	for index := range idle {
		idle[index].CapturedAt = idle[0].CapturedAt.Add(time.Duration(index) * 12 * time.Hour)
	}
	if row, ok := CapacityOf(idle); !ok || row.Verdict != "spare" {
		t.Fatalf("idle host: %+v", row)
	}
	if _, ok := CapacityOf(idle[:3]); ok {
		t.Fatal("three samples are not a month")
	}
}
