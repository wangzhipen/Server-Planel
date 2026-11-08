package alerts

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// OperatorUnusual fires when a metric rises past its usual range: the past
// week's mean plus Threshold standard deviations, so each host gets its own
// line. It needs Prometheus history.
const OperatorUnusual = "unusual"

var usualMetrics = map[string]bool{"cpu_percent": true, "memory_percent": true, "load_1": true, "disk_percent": true}

// usualMinimumSpread keeps a flat series (an idle host at 1% CPU) from
// alerting on the smallest bump: the spread counts as at least this share
// of the mean, and at least one unit.
const usualMinimumSpread = 0.05

type usualEntry struct {
	mean, stddev float64
	at           time.Time
	ok           bool
}

type usualState struct {
	usualMu    sync.Mutex
	usualCache map[string]usualEntry
}

// usualThreshold is the line for a host's metric, read at most once an hour.
func (s *Service) usualThreshold(ctx context.Context, client *monitoring.PrometheusClient, metric monitoring.MetricName, hostID string, sigmas float64) (float64, bool) {
	key := string(metric) + "|" + hostID
	now := s.now()
	s.usualMu.Lock()
	entry, cached := s.usualCache[key]
	s.usualMu.Unlock()
	if !cached || now.Sub(entry.at) >= time.Hour {
		mean, stddev, err := client.QueryUsual(ctx, metric, hostID)
		entry = usualEntry{mean: mean, stddev: stddev, at: now, ok: err == nil && !math.IsNaN(mean) && !math.IsNaN(stddev)}
		s.usualMu.Lock()
		if s.usualCache == nil {
			s.usualCache = map[string]usualEntry{}
		}
		s.usualCache[key] = entry
		s.usualMu.Unlock()
	}
	if !entry.ok {
		return 0, false
	}
	return usualLine(entry.mean, entry.stddev, sigmas), true
}

func usualLine(mean, stddev, sigmas float64) float64 {
	spread := math.Max(stddev, math.Max(mean*usualMinimumSpread, 1))
	return math.Round((mean+sigmas*spread)*100) / 100
}
