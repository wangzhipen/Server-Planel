package monitoring

import (
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricRegistryRejectsHighCardinalityLabelsAndRendersBoundedMetrics(t *testing.T) {
	registry := NewMetricRegistry()
	if err := registry.Set("server_panel_host_cpu_usage_percent", 42, map[string]string{"host_id": "host-1", "request_id": "secret"}); err != ErrMetricLabel {
		t.Fatalf("unsafe label error=%v", err)
	}
	if err := registry.Set("server_panel_host_cpu_usage_percent", 42, map[string]string{"host_id": "host-1", "host_name": "node"}); err != nil {
		t.Fatal(err)
	}
	text := registry.PrometheusText()
	if !strings.Contains(text, `server_panel_host_cpu_usage_percent{host_id="host-1",host_name="node"} 42`) {
		t.Fatalf("rendered metrics=%s", text)
	}
	if strings.Contains(text, "secret") {
		t.Fatal("unsafe label leaked into exposition")
	}
	request := httptest.NewRequest("GET", "/metrics", nil)
	response := httptest.NewRecorder()
	registry.Handler().ServeHTTP(response, request)
	if response.Code != 200 || !strings.Contains(response.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("metrics response=%d headers=%v", response.Code, response.Header())
	}
}

func TestMetricRegistryRecordSampleUsesPrometheusNamesAndNoDynamicLabels(t *testing.T) {
	registry := NewMetricRegistry()
	sample := Sample{CapturedAt: time.Now().UTC(), Hostname: "node", OS: "linux", CPU: CPUSample{Usage: 12}, Memory: MemorySample{Usage: 34, UsedBytes: 10, TotalBytes: 20}, Load: LoadSample{One: 1, Five: 2, Fifteen: 3}, Disk: []DiskSample{{Mount: "/", Usage: 50, UsedBytes: 5, TotalBytes: 10}}, Network: []NetworkSample{{Interface: "eth0", ReceiveBytes: 100, TransmitBytes: 200}}}
	if err := registry.RecordSample("host-1", "node", sample); err != nil {
		t.Fatal(err)
	}
	text := registry.PrometheusText()
	for _, name := range []string{"server_panel_host_online", "server_panel_host_cpu_usage_percent", "server_panel_host_memory_used_bytes", "server_panel_host_network_receive_bytes_total", "server_panel_host_load15"} {
		if !strings.Contains(text, name) {
			t.Fatalf("metric %s missing from exposition", name)
		}
	}
	for _, forbidden := range []string{"request_id", "task_id", "conversation_id", "file_path"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("forbidden dynamic label %s present", forbidden)
		}
	}
}

func TestMetricRegistryRejectsInvalidTelemetryAndDoesNotInventDiskData(t *testing.T) {
	registry := NewMetricRegistry()
	invalid := Sample{CapturedAt: time.Now().UTC(), CPU: CPUSample{Usage: math.NaN()}}
	if err := registry.RecordSample("host-1", "node", invalid); err != ErrMetricValue {
		t.Fatalf("NaN sample error=%v", err)
	}
	negative := Sample{CapturedAt: time.Now().UTC(), CPU: CPUSample{Usage: -1}}
	if err := registry.RecordSample("host-1", "node", negative); err != ErrMetricValue {
		t.Fatalf("negative sample error=%v", err)
	}
	valid := Sample{CapturedAt: time.Now().UTC(), CPU: CPUSample{Usage: 0}, Memory: MemorySample{Usage: 0}}
	if err := registry.RecordSample("host-1", "node", valid); err != nil {
		t.Fatal(err)
	}
	text := registry.PrometheusText()
	if strings.Contains(text, `server_panel_host_disk_usage_percent{host_id="host-1"}`) {
		t.Fatal("missing disk sample must not be emitted as a zero-valued disk")
	}
	if !strings.Contains(text, "server_panel_host_sample_timestamp_seconds") {
		t.Fatal("sample timestamp metric missing")
	}
}
