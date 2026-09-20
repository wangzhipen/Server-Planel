package api

import (
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestMonitoringDataQualityDistinguishesNoDataStaleAndPending(t *testing.T) {
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	noData := monitoringDataQuality(monitoring.Sample{}, string(monitoring.PrometheusNotConfigured), now)
	if !noData.NoData || noData.Status != "NO_DATA" || noData.ErrorCode != "MONITORING_NO_DATA" {
		t.Fatalf("no data quality=%+v", noData)
	}
	pending := monitoringDataQuality(monitoring.Sample{CapturedAt: now, Source: "agent"}, string(monitoring.PrometheusNotConfigured), now)
	if pending.NoData || pending.Status != "MONITORING_PENDING" || pending.ErrorCode != "PROMETHEUS_NOT_READY" {
		t.Fatalf("pending quality=%+v", pending)
	}
	stale := monitoringDataQuality(monitoring.Sample{CapturedAt: now.Add(-6 * time.Minute), Source: "direct_ssh"}, string(monitoring.PrometheusRunning), now)
	if stale.NoData || !stale.Stale || stale.Status != "STALE" || stale.ErrorCode != "MONITORING_STALE" {
		t.Fatalf("stale quality=%+v", stale)
	}
}
