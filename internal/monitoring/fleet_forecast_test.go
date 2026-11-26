package monitoring

import (
	"testing"
	"time"
)

func TestEvaluateHostCapacityRisksAndIdle(t *testing.T) {
	base := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)

	// Rapidly filling disk: 70% -> 88% in 6 days (+3%/day => ~2.3 days left => critical)
	var critPts []HistoryPoint
	for d := 0; d < 7; d++ {
		critPts = append(critPts, HistoryPoint{
			CapturedAt: base.Add(time.Duration(d) * 24 * time.Hour),
			CPU:        Metric{Maximum: 40},
			Memory:     Metric{Maximum: 50},
			DiskUsage:  Metric{Maximum: 70 + float64(d)*3},
		})
	}
	crit := EvaluateHostCapacity("h-crit", "db-01", critPts)
	if crit.Risk != "critical" || !crit.Disk.Warning7Days {
		t.Fatalf("expected critical risk, got %+v", crit)
	}

	// Idle host: 14 hourly points all <10% CPU and <20% mem
	var idlePts []HistoryPoint
	for h := 0; h < 14; h++ {
		idlePts = append(idlePts, HistoryPoint{
			CapturedAt: base.Add(time.Duration(h) * time.Hour),
			CPU:        Metric{Maximum: 4.5},
			Memory:     Metric{Maximum: 18.0},
			DiskUsage:  Metric{Maximum: 22.0},
		})
	}
	idle := EvaluateHostCapacity("h-idle", "dev-01", idlePts)
	if idle.Risk != "idle" || !idle.IdleCandidate {
		t.Fatalf("expected idle host, got %+v", idle)
	}

	report := BuildFleetCapacityReport([]HostCapacityItem{idle, crit}, base)
	if report.Summary.CriticalCount != 1 || report.Summary.IdleCount != 1 || report.Hosts[0].HostID != "h-crit" {
		t.Fatalf("unexpected fleet report: %+v", report)
	}
}
