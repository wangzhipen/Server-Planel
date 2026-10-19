package monitoring

import (
	"testing"
	"time"
)

func TestRegistryKeepsOneIdentityPerHost(t *testing.T) {
	registry := NewMetricRegistry()
	sample := Sample{CapturedAt: time.Now(), OS: "linux", Hostname: "web01-64.125", CPU: CPUSample{Usage: 4}}
	if err := registry.RecordSample("h1", "web01", sample); err != nil {
		t.Fatal(err)
	}
	// The monitoring view saves without a name; it must reuse "web01"
	// rather than add a second series under the machine hostname.
	if err := (&PrometheusHistoryRepository{Registry: registry}).Save(nil, "h1", sample); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, item := range registry.Snapshot() {
		if item.Name == "server_panel_host_cpu_usage_percent" && item.Labels["host_id"] == "h1" {
			count++
			if item.Labels["host_name"] != "web01" {
				t.Fatalf("labels = %v", item.Labels)
			}
		}
	}
	if count != 1 {
		t.Fatalf("cpu series for h1 = %d, want 1", count)
	}
	// A rename replaces the old series instead of keeping both.
	if err := registry.RecordSample("h1", "web01-new", sample); err != nil {
		t.Fatal(err)
	}
	for _, item := range registry.Snapshot() {
		if item.Labels["host_id"] == "h1" && item.Labels["host_name"] != "web01-new" {
			t.Fatalf("stale series kept: %s %v", item.Name, item.Labels)
		}
	}
}
