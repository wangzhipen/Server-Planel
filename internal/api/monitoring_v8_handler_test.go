package api

import (
	"reflect"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

func TestMonitoringDataQualityUsesLiveSampleEvenWhenPrometheusIsUnavailable(t *testing.T) {
	now := time.Date(2026, 9, 20, 0, 0, 0, 0, time.UTC)
	noData := monitoringDataQuality(monitoring.Sample{}, string(monitoring.PrometheusNotConfigured), now)
	if !noData.NoData || noData.Status != "NO_DATA" || noData.ErrorCode != "MONITORING_NO_DATA" {
		t.Fatalf("no data quality=%+v", noData)
	}
	live := monitoringDataQuality(monitoring.Sample{CapturedAt: now, Source: "direct_ssh"}, string(monitoring.PrometheusDegraded), now)
	if live.NoData || live.Status != "AVAILABLE" || live.ErrorCode != "" {
		t.Fatalf("fresh direct sample was hidden by the history backend: %+v", live)
	}
	stale := monitoringDataQuality(monitoring.Sample{CapturedAt: now.Add(-6 * time.Minute), Source: "direct_ssh"}, string(monitoring.PrometheusRunning), now)
	if stale.NoData || !stale.Stale || stale.Status != "STALE" || stale.ErrorCode != "MONITORING_STALE" {
		t.Fatalf("stale quality=%+v", stale)
	}
}

func TestMonitoringDataQualityMarksOfflineAgentSampleUnavailable(t *testing.T) {
	now := time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC)
	quality := monitoringDataQuality(monitoring.Sample{
		CapturedAt:       now.Add(-90 * time.Second),
		Source:           "agent",
		ConnectionStatus: "offline",
	}, string(monitoring.PrometheusRunning), now)
	if quality.Status != "DEGRADED" || !quality.Stale || !quality.NoData || quality.ErrorCode != "AGENT_OFFLINE" {
		t.Fatalf("offline agent quality=%+v, want stale degraded data with AGENT_OFFLINE", quality)
	}
}

func TestMonitoringCurrentSampleRedactsOfflineAgentMetrics(t *testing.T) {
	sample := monitoring.Sample{
		CapturedAt:       time.Date(2026, 9, 23, 23, 58, 30, 0, time.UTC),
		Source:           "agent",
		ConnectionStatus: "offline",
		CPU:              monitoring.CPUSample{Usage: 82.5},
		Memory:           monitoring.MemorySample{Usage: 91.2},
	}
	quality := monitoringDataQuality(sample, string(monitoring.PrometheusRunning), time.Date(2026, 9, 24, 0, 0, 0, 0, time.UTC))
	got := monitoringCurrentSample(sample, quality)
	want := map[string]any{"source": "agent", "connectionStatus": "offline"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("offline sample payload=%#v, want %#v", got, want)
	}
}
