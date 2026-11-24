package monitoring

import (
	"testing"
	"time"
)

func TestComputeMetricForecastGrowingAndStable(t *testing.T) {
	base := time.Now().UTC().Add(-4 * 24 * time.Hour)
	growing := []HistoryPoint{
		{CapturedAt: base, DiskUsage: Metric{Maximum: 60}, Memory: Metric{Maximum: 50}},
		{CapturedAt: base.Add(24 * time.Hour), DiskUsage: Metric{Maximum: 66}, Memory: Metric{Maximum: 50}},
		{CapturedAt: base.Add(48 * time.Hour), DiskUsage: Metric{Maximum: 72}, Memory: Metric{Maximum: 49}},
		{CapturedAt: base.Add(72 * time.Hour), DiskUsage: Metric{Maximum: 78}, Memory: Metric{Maximum: 50}},
		{CapturedAt: base.Add(96 * time.Hour), DiskUsage: Metric{Maximum: 84}, Memory: Metric{Maximum: 50}},
	}

	disk := ComputeMetricForecast("disk", growing, func(p HistoryPoint) float64 { return p.DiskUsage.Maximum }, 95)
	if !disk.Warning7Days || disk.DaysUntilFull <= 0 || disk.DaysUntilFull > 3 {
		t.Fatalf("expected disk warning within ~1.8 days, got %+v", disk)
	}

	mem := ComputeMetricForecast("memory", growing, func(p HistoryPoint) float64 { return p.Memory.Maximum }, 95)
	if mem.Warning7Days || mem.DaysUntilFull != -1 {
		t.Fatalf("expected stable memory forecast, got %+v", mem)
	}
}
