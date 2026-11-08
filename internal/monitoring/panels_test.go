package monitoring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEveryPanelBuildsAHostScopedQuery(t *testing.T) {
	seen := map[string]bool{}
	for _, section := range PanelSections() {
		for _, panel := range section.Panels {
			if seen[panel.ID] {
				t.Fatalf("panel %s appears twice", panel.ID)
			}
			seen[panel.ID] = true
			if len(panel.Queries) == 0 || grafanaUnits[panel.Unit] == "" {
				t.Fatalf("panel %s is incomplete", panel.ID)
			}
			for _, query := range panel.Queries {
				expr := panelExpr(query.Expr, "host-1", 60)
				if strings.Contains(expr, "{{") || strings.Contains(expr, "$r") || !strings.Contains(expr, `host_id="host-1"`) {
					t.Fatalf("panel %s: %s", panel.ID, expr)
				}
				// Every series in a query must be limited to the host.
				if len(metricNamesIn(query.Expr)) != strings.Count(expr, `host_id="host-1"`) {
					t.Fatalf("panel %s leaves a series unscoped: %s", panel.ID, expr)
				}
				for _, metric := range metricNamesIn(query.Expr) {
					if _, known := metricHelp[metric]; !known {
						t.Fatalf("panel %s reads %s, which nothing publishes", panel.ID, metric)
					}
				}
			}
		}
	}
}

func metricNamesIn(expr string) []string {
	out := []string{}
	for _, field := range strings.FieldsFunc(expr, func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) {
		if strings.HasPrefix(field, "node_") || strings.HasPrefix(field, "server_panel_") {
			out = append(out, field)
		}
	}
	return out
}

func TestQueryPanelRefusesWhatIsNotInTheCatalog(t *testing.T) {
	client, err := NewPrometheusClient("http://127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := client.QueryPanel(context.Background(), "up", "h", now.Add(-time.Hour), now); err == nil {
		t.Fatal("a name outside the catalog was accepted")
	}
	if _, err := client.QueryPanel(context.Background(), "cpu_usage", `h"} or up{x="`, now.Add(-time.Hour), now); err == nil {
		t.Fatal("a host ID that escapes the selector was accepted")
	}
	if _, err := client.QueryPanel(context.Background(), "cpu_usage", "h", now.Add(-40*24*time.Hour), now); err == nil {
		t.Fatal("a window beyond the limit was accepted")
	}
}

func TestQueryPanelNamesSeriesFromTheirLabels(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		queries = append(queries, request.URL.Query().Get("query"))
		_, _ = writer.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[
			{"metric":{"device":"vda"},"values":[[100,"1.5"],[160,"2.5"]]},
			{"metric":{"device":"sda"},"values":[[100,"NaN"],[160,"3"]]}]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	data, err := client.QueryPanel(context.Background(), "disk_throughput", "host-1", time.Unix(0, 0), time.Unix(3600, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(queries) != 2 || !strings.Contains(queries[1], `node_disk_written_bytes_total{host_id="host-1"}[60s]`) {
		t.Fatalf("queries: %q", queries)
	}
	if data.Step != 15 || len(data.Series) != 4 {
		t.Fatalf("step %d, %d series", data.Step, len(data.Series))
	}
	first, written := data.Series[0], data.Series[3]
	if first.Name != "sda read" || first.NameZh != "sda 读" || first.Negate || !written.Negate {
		t.Fatalf("series: %+v %+v", first, written)
	}
	if last := first.Points[len(first.Points)-1]; last != [2]float64{160, 3} {
		t.Fatalf("points: %v", first.Points)
	}
}

func TestSameNamedSeriesBecomeOneLine(t *testing.T) {
	merged := mergeSameName([]PanelSeries{
		{Name: "Busy", Points: [][2]float64{{30, 5}, {45, 6}}},
		{Name: "Other", Points: [][2]float64{{0, 1}}},
		{Name: "Busy", Points: [][2]float64{{0, 1}, {15, 2}, {30, 9}}},
	})
	if len(merged) != 2 || merged[1].Name != "Other" {
		t.Fatalf("%+v", merged)
	}
	want := [][2]float64{{0, 1}, {15, 2}, {30, 9}, {45, 6}}
	if len(merged[0].Points) != len(want) {
		t.Fatalf("%v", merged[0].Points)
	}
	for index, point := range want {
		if merged[0].Points[index] != point {
			t.Fatalf("%v", merged[0].Points)
		}
	}
}

func TestWritersWordingTheOSDifferentlyKeepOneSeries(t *testing.T) {
	registry := NewMetricRegistry()
	sample := Sample{CapturedAt: time.Now(), OS: "Linux", Memory: MemorySample{TotalBytes: 100, AvailableBytes: 40}}
	if err := registry.RecordSample("host-1", "web", sample); err != nil {
		t.Fatal(err)
	}
	sample.OS = "CentOS Linux 7"
	if err := registry.RecordSample("host-1", "", sample); err != nil {
		t.Fatal(err)
	}
	text := registry.PrometheusText()
	if !strings.Contains(text, `server_panel_host_online{host_id="host-1",host_name="web",os="Linux"}`) || strings.Contains(text, "CentOS") {
		t.Fatalf("identity changed:\n%s", text)
	}
}

func TestHostDisksCountABindMountOnce(t *testing.T) {
	disks := HostDisks([]DiskSample{
		{Mount: "/etc", Filesystem: "/dev/vda1"},
		{Mount: "/", Filesystem: "/dev/vda1"},
		{Mount: "/data", Filesystem: "/dev/vdb1"},
		{Mount: "C:", Filesystem: "NTFS"},
		{Mount: "D:", Filesystem: "NTFS"},
	})
	if len(disks) != 4 || disks[0].Mount != "/" || disks[1].Mount != "/data" {
		t.Fatalf("%+v", disks)
	}
}

func TestPanelStepStaysWithinThePointLimit(t *testing.T) {
	for _, window := range []time.Duration{time.Minute, 15 * time.Minute, time.Hour, 24 * time.Hour, 7 * 24 * time.Hour, panelMaxWindow} {
		step := panelStep(window)
		if step < 15 || int64(window.Seconds())/step > panelMaxPoints {
			t.Fatalf("%v: step %d", window, step)
		}
	}
}

func TestRecordSamplePublishesNodeSeries(t *testing.T) {
	registry := NewMetricRegistry()
	sample := Sample{CapturedAt: time.Now(), OS: "Linux", Memory: MemorySample{TotalBytes: 100, AvailableBytes: 40}, Node: &NodeSample{
		CPUSeconds:  map[string]float64{"user": 12},
		Disks:       []NodeDisk{{Device: "vda", ReadBytes: 7}},
		Filesystems: []NodeFilesystem{{Mount: "/", Type: "ext4", Device: "/dev/vda1", SizeBytes: 50}},
		Network:     []NodeNetwork{{Interface: "eth0", RXBytes: 9}},
	}}
	if err := registry.RecordSample("host-1", "web", sample); err != nil {
		t.Fatal(err)
	}
	text := registry.PrometheusText()
	for _, want := range []string{`node_cpu_seconds_total{host_id="host-1",host_name="web",mode="user",os="Linux"} 12`, `node_disk_read_bytes_total{device="vda",host_id="host-1"`, `node_filesystem_size_bytes{device="/dev/vda1",fstype="ext4",host_id="host-1"`, `node_network_receive_bytes_total{device="eth0",host_id="host-1"`} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s in\n%s", want, text)
		}
	}
	// A device name the labels refuse costs only that series, not the sample.
	sample.Node.Network = []NodeNetwork{{Interface: "bad\nname", RXBytes: 1}}
	if err := registry.RecordSample("host-1", "web", sample); err != nil {
		t.Fatalf("unsafe device name failed the sample: %v", err)
	}
	if strings.Contains(registry.PrometheusText(), "bad") {
		t.Fatal("an unsafe label value was published")
	}
	// A device the host no longer lists leaves the dashboards.
	sample.Node.Filesystems = []NodeFilesystem{{Mount: "/data", Type: "ext4", SizeBytes: 50}}
	if err := registry.RecordSample("host-1", "web", sample); err != nil {
		t.Fatal(err)
	}
	if text := registry.PrometheusText(); strings.Contains(text, `mountpoint="/"`) || !strings.Contains(text, `mountpoint="/data"`) {
		t.Fatalf("stale filesystem series: %s", text)
	}
	// Before the first sample nothing claims a host has these series.
	if strings.Contains(NewMetricRegistry().PrometheusText(), "node_cpu_seconds_total") {
		t.Fatal("node series exist without a host")
	}
}

func TestGrafanaDashboardIsImportable(t *testing.T) {
	raw, err := GrafanaDashboard()
	if err != nil {
		t.Fatal(err)
	}
	var dashboard struct {
		Panels []struct {
			Type    string `json:"type"`
			Targets []struct {
				Expr string `json:"expr"`
			} `json:"targets"`
		} `json:"panels"`
	}
	if err := json.Unmarshal(raw, &dashboard); err != nil {
		t.Fatal(err)
	}
	graphs := 0
	for _, panel := range dashboard.Panels {
		for _, target := range panel.Targets {
			if !strings.Contains(target.Expr, `host_id="$host_id"`) || strings.Contains(target.Expr, "{{") || strings.Contains(target.Expr, "$r]") {
				t.Fatalf("expression: %s", target.Expr)
			}
		}
		if panel.Type == "timeseries" {
			graphs++
		}
	}
	if graphs < 10 {
		t.Fatalf("%d graphs", graphs)
	}
}

func TestPanelBaselinesReadTheWeekBefore(t *testing.T) {
	var queries []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		query := request.URL.Query().Get("query")
		queries = append(queries, query)
		value := "40"
		if strings.HasPrefix(query, "stddev_over_time") {
			value = "5"
		}
		_, _ = writer.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"metric":{},"value":[1700000000,"` + value + `"]}]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	baselines, err := client.QueryPanelBaselines(context.Background(), "cpu_usage", "host-6f8db80c-77ac-45cd-a427-19755db8ec68", time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(baselines) != 1 || baselines[0].Mean != 40 || baselines[0].Stddev != 5 || baselines[0].Name != "Busy" {
		t.Fatalf("baselines %+v", baselines)
	}
	if len(queries) != 2 || !strings.Contains(queries[0], `[7d:5m]`) || !strings.Contains(queries[0], `host_id="host-6f8db80c-77ac-45cd-a427-19755db8ec68"`) {
		t.Fatalf("queries %v", queries)
	}
	if _, _, err := client.QueryCompare(context.Background(), "cpu_usage", nil, time.Now().Add(-time.Hour), time.Now()); err == nil {
		t.Fatal("an empty comparison was accepted")
	}
}
