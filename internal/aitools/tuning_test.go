package aitools

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/alerts"
)

func TestSuggestThreshold(t *testing.T) {
	noisy := alerts.Rule{Metric: "cpu_percent", Operator: ">", Threshold: 80, DurationSeconds: 60}
	if got := suggestThreshold(noisy, 82, 99, 12); !strings.Contains(got, "阈值调到 95") {
		t.Fatalf("noisy rule near its p95: %q", got)
	}
	if got := suggestThreshold(noisy, 30, 99, 8); !strings.Contains(got, "持续时间延长到 300") {
		t.Fatalf("spiky rule: %q", got)
	}
	if got := suggestThreshold(noisy, 30, 60, 1); got != "" {
		t.Fatalf("a quiet, sensible rule stays: %q", got)
	}
	loose := alerts.Rule{Metric: "disk_percent", Operator: ">", Threshold: 97}
	if got := suggestThreshold(loose, 20, 30, 0); !strings.Contains(got, "偏松") {
		t.Fatalf("loose rule: %q", got)
	}
	if percentile([]float64{5, 1, 3, 2, 4}, 0.5) != 3 || percentile([]float64{5, 1}, 1) != 5 {
		t.Fatal("percentile")
	}
}
