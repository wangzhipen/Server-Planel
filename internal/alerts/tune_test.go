package alerts

import (
	"testing"
	"time"
)

func TestFatigueAndSuggestions(t *testing.T) {
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	since := now.AddDate(0, 0, -30)
	cpu := Rule{ID: "cpu", Name: "CPU", Metric: "cpu_percent", Operator: ">", Threshold: 80, Severity: "warning", DurationSeconds: 60}
	spiky := Rule{ID: "spiky", Name: "Load spikes", Metric: "load_1", Operator: ">", Threshold: 8, Severity: "warning", DurationSeconds: 60}
	quiet := Rule{ID: "quiet", Name: "Rare", Metric: "memory_percent", Operator: ">", Threshold: 90}
	instances := []Instance{}
	add := func(rule string, at time.Time, minutes int, peak float64) {
		item := Instance{RuleID: rule, HostID: "h1", FirstObservedAt: at, FiredAt: at.Add(time.Minute), PeakValue: peak}
		if minutes > 0 {
			item.ResolvedAt = at.Add(time.Duration(minutes) * time.Minute)
		}
		instances = append(instances, item)
	}
	// CPU: 12 alerts, peaks 81..92, each 20 minutes.
	for i := 0; i < 12; i++ {
		add("cpu", now.Add(-time.Duration(i+1)*24*time.Hour), 20, 81+float64(i))
	}
	// Load: 6 alerts, 4 of them over within 3 minutes.
	for i := 0; i < 6; i++ {
		minutes := 3
		if i >= 4 {
			minutes = 40
		}
		add("spiky", now.Add(-time.Duration(i+1)*time.Hour), minutes, 12)
	}
	add("quiet", now.Add(-time.Hour), 5, 95)
	add("cpu", now.AddDate(0, 0, -40), 5, 99)                            // outside the window
	instances = append(instances, Instance{RuleID: "cpu", HostID: "h2"}) // never fired

	items := Fatigue([]Rule{quiet, spiky, cpu}, instances, map[string]int{"cpu": 1, "spiky": 4}, since, 10)
	if len(items) != 2 || items[0].RuleID != "cpu" || items[0].Firings != 12 || items[1].RuleID != "spiky" {
		t.Fatalf("items %+v", items)
	}
	if items[0].AverageMinutes != 20 || items[1].Brief != 4 || !items[0].RarelyAcknowledged() || items[1].RarelyAcknowledged() {
		t.Fatalf("records %+v", items)
	}

	// P95 of 85.3 → threshold 86: alerts peaking at 81..86 would not fire.
	suggestion := Suggest(items[0], instances, since, 85.3, true)
	if suggestion == nil || suggestion.Kind != "threshold" || suggestion.Threshold != 86 || suggestion.Avoided != 6 {
		t.Fatalf("threshold suggestion %+v", suggestion)
	}
	// P95 below the threshold: spikes, so a longer duration (5 minutes) that
	// the four 3-minute alerts would not have reached.
	suggestion = Suggest(items[1], instances, since, 3.2, true)
	if suggestion == nil || suggestion.Kind != "duration" || suggestion.DurationSeconds != 300 || suggestion.Avoided != 4 {
		t.Fatalf("duration suggestion %+v", suggestion)
	}
	// Pinned near 100%: no threshold helps; long alerts: no duration either.
	if got := Suggest(items[0], instances, since, 99.6, true); got != nil {
		t.Fatalf("pinned %+v", got)
	}
	// No history: only the duration rule could apply, and these were long.
	if got := Suggest(items[0], instances, since, 0, false); got != nil {
		t.Fatalf("no history %+v", got)
	}
	// Below-threshold rules are not tuned.
	below := items[0]
	below.Operator = "<"
	if got := Suggest(below, instances, since, 85, true); got != nil {
		t.Fatalf("operator < %+v", got)
	}
}

func TestPercentile(t *testing.T) {
	values := []float64{}
	for i := 1; i <= 100; i++ {
		values = append(values, float64(i))
	}
	if p, ok := Percentile(values, 0.95); !ok || p != 95 {
		t.Fatalf("p95 %v", p)
	}
	if _, ok := Percentile(nil, 0.95); ok {
		t.Fatal("empty")
	}
}
