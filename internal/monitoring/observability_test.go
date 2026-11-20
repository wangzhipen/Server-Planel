package monitoring

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type observabilityHosts struct{ items []hosts.Host }

func (r observabilityHosts) AccessibleHosts(hosts.User) ([]hosts.Host, error) { return r.items, nil }
func (r observabilityHosts) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	for _, item := range r.items {
		if item.ID == id {
			return item, nil
		}
	}
	return hosts.Host{}, hosts.ErrDenied
}

type observabilityCollector struct {
	samples map[string]Sample
	errors  map[string]error
}

func (c observabilityCollector) Collect(_ context.Context, _ hosts.User, id string) (Sample, error) {
	if err := c.errors[id]; err != nil {
		return Sample{}, err
	}
	return c.samples[id], nil
}

func TestObservabilitySummaryAggregatesHostsAndDoesNotTurnFailuresIntoZero(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "online", Name: "Online", Address: "10.0.0.1", Enabled: true}, {ID: "offline", Name: "Offline", Address: "10.0.0.2", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"online": {CapturedAt: now, CPU: CPUSample{Usage: 42}, Memory: MemorySample{Usage: 12}, Disk: []DiskSample{{Usage: 20}}}},
		errors:  map[string]error{"offline": errors.New("connection refused")},
	}, nil)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Hosts.Total != 2 || result.Hosts.Online != 1 || result.Hosts.Offline != 1 {
		t.Fatalf("hosts = %#v", result.Hosts)
	}
	if result.Hosts.Items[1].Metrics.CPU.Available {
		t.Fatalf("offline metric = %#v", result.Hosts.Items[1].Metrics.CPU)
	}
	if result.Hosts.Items[0].Metrics.CPU.Value == nil || *result.Hosts.Items[0].Metrics.CPU.Value != 42 {
		t.Fatalf("online metric = %#v", result.Hosts.Items[0].Metrics.CPU)
	}
}

func TestObservabilitySummaryDetailDescribesTheFullestDiskAndRealInterfaces(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "linux", Name: "Linux", Address: "10.0.0.1", Enabled: true}, {ID: "windows", Name: "Windows", Address: "10.0.0.2", Enabled: true}, {ID: "gone", Name: "Gone", Address: "10.0.0.3", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{
			"linux": {CapturedAt: now, OS: "Ubuntu", Load: LoadSample{One: 0.5, Five: 0.25, Fifteen: 0.1}, Memory: MemorySample{UsedBytes: 1, TotalBytes: 4},
				Disk:    []DiskSample{{Mount: "/", Usage: 20, UsedBytes: 2, TotalBytes: 10}, {Mount: "/data", Usage: 60, UsedBytes: 6, TotalBytes: 10}},
				Network: []NetworkSample{{Interface: "eth0", ReceiveBytes: 100, TransmitBytes: 10, ReceiveRateBytes: 5, TransmitRateBytes: 1}, {Interface: "lo", ReceiveBytes: 900, TransmitBytes: 900, ReceiveRateBytes: 90, TransmitRateBytes: 90}, {Interface: "docker0", ReceiveBytes: 70, TransmitBytes: 70, ReceiveRateBytes: 7, TransmitRateBytes: 7}}},
			"windows": {CapturedAt: now, OS: "Microsoft Windows Server 2022"},
		},
		errors: map[string]error{"gone": errors.New("connection refused")},
	}, nil)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	linux, windows, gone := result.Hosts.Items[0], result.Hosts.Items[1], result.Hosts.Items[2]
	if linux.Detail == nil || linux.Detail.DiskMount != "/data" || linux.Detail.DiskUsedBytes != 6 || len(linux.Detail.Load) != 3 || linux.Detail.MemoryTotalBytes != 4 {
		t.Fatalf("linux detail = %+v", linux.Detail)
	}
	if linux.Detail.NetworkReceiveBytes != 100 || linux.Detail.NetworkTransmitBytes != 10 || *linux.Metrics.NetworkReceive.Value != 5 {
		t.Fatalf("traffic must leave out the loopback and bridges: detail=%+v rate=%v", linux.Detail, *linux.Metrics.NetworkReceive.Value)
	}
	if windows.Detail == nil || windows.Detail.Load != nil {
		t.Fatalf("Windows reports no load, not a load of zero: %+v", windows.Detail)
	}
	if gone.Detail != nil {
		t.Fatalf("an offline host has no detail: %+v", gone.Detail)
	}
}

func TestObservabilityReportsAgentStateSeparatelyFromHostStatus(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "agent-host", Name: "agent", Address: "10.0.0.3", ConnectionMode: "agent", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"agent-host": {CapturedAt: now, CPU: CPUSample{Usage: 20}}},
	}, nil)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hosts.Items) != 1 || result.Hosts.Items[0].CollectionMode != "agent" || result.Hosts.Items[0].AgentState != "online" {
		t.Fatalf("agent state = %#v", result.Hosts.Items)
	}
}

func TestObservabilityShowsAQuietAgentOfflineBeforeItsSampleAges(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 10, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "agent-host", Name: "agent", Address: "10.0.0.3", ConnectionMode: "agent", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"agent-host": {CapturedAt: now.Add(-2 * time.Minute), ConnectionStatus: "offline", CPU: CPUSample{Usage: 20}}},
	}, nil)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hosts.Items) != 1 || result.Hosts.Items[0].Status == "online" || result.Hosts.Online != 0 {
		t.Fatalf("powered-off host still online: %+v", result.Hosts)
	}
}

func TestObservabilityMarksOldSamplesStale(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 10, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "stale-host", Name: "stale", Address: "10.0.0.4", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"stale-host": {CapturedAt: now.Add(-staleSampleAfter - time.Second), CPU: CPUSample{Usage: 90}}},
	}, nil)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Hosts.Items) != 1 || result.Hosts.Items[0].Status != "stale" || result.Hosts.Items[0].MonitoringState != "stale" {
		t.Fatalf("stale summary=%+v", result.Hosts.Items)
	}
}

func TestObservabilityStaleAgentHostWithAgentAwayIsOffline(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 10, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "agent-host", Name: "a", Address: "10.0.0.5", Enabled: true, ConnectionMode: "agent"}}}, observabilityCollector{
		samples: map[string]Sample{"agent-host": {CapturedAt: now.Add(-staleSampleAfter - time.Second), CPU: CPUSample{Usage: 9}}},
	}, nil)
	service.Now = func() time.Time { return now }
	away := false
	service.AgentAway = func(context.Context, string) bool { return away }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Hosts.Items[0]; got.Status != "stale" || got.AgentState != "stale" {
		t.Fatalf("connected Agent, late sample = %+v", got)
	}
	away = true
	result, err = service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Hosts.Items[0]; got.Status != "offline" || got.MonitoringState != "agent_offline" || got.AgentState != "offline" || got.Readiness != ReadinessOffline {
		t.Fatalf("Agent away = %+v", got)
	}
	single, err := service.Host(context.Background(), hosts.User{ID: "u", Role: "member"}, "agent-host")
	if err != nil {
		t.Fatal(err)
	}
	if single.Status != "offline" || single.MonitoringState != "agent_offline" {
		t.Fatalf("host view, Agent away = %+v", single)
	}
}

func TestObservabilityDoesNotMarkFreshHostReadyWithoutPrometheus(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "host-1", Name: "web", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"host-1": {CapturedAt: now, CPU: CPUSample{Usage: 12}}},
	}, nil)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Hosts.Items[0].Readiness; got != ReadinessMonitoringPending {
		t.Fatalf("readiness=%q want=%q", got, ReadinessMonitoringPending)
	}
	if result.Availability.State != "degraded" {
		t.Fatalf("availability=%#v", result.Availability)
	}
}

func TestObservabilityRequiresPrometheusFirstSampleBeforeReady(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var firstSample atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/-/healthy", "/-/ready":
			_, _ = w.Write([]byte("Prometheus is Ready.\n"))
		case "/api/v1/query":
			if firstSample.Load() {
				stamp := strconv.FormatInt(now.Unix(), 10)
				_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[{"value":[` + stamp + `,"` + stamp + `"]}]}}`))
			} else {
				_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"vector","result":[]}}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "host-1", Name: "web", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"host-1": {CapturedAt: now, CPU: CPUSample{Usage: 12}}},
	}, client)
	service.Now = func() time.Time { return now }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Hosts.Items[0].Readiness; got != ReadinessMonitoringPending {
		t.Fatalf("without first sample readiness=%q", got)
	}
	service.Cache = NewMetricsCache(nil)
	firstSample.Store(true)
	result, err = service.Summary(context.Background(), hosts.User{ID: "u2", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if got := result.Hosts.Items[0].Readiness; got != ReadinessReady {
		t.Fatalf("with first sample readiness=%q", got)
	}
}

func TestObservabilityTrendsUseFixedPrometheusQueriesAndTrendCache(t *testing.T) {
	var queries atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/query_range" {
			http.NotFound(writer, request)
			return
		}
		queries.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"host_id":"host-1"},"values":[[1725148800,"42"]]}]}}`))
	}))
	defer server.Close()
	client, err := NewPrometheusClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "host-1", Address: "10.0.0.1", Enabled: true}}}, nil, client)
	first, err := service.Trends(context.Background(), hosts.User{ID: "u", Role: "member"}, "host-1", "15m")
	if err != nil || first.Availability.State != "available" || len(first.Points) != 5 {
		t.Fatalf("first trends = %#v, %v", first, err)
	}
	second, err := service.Trends(context.Background(), hosts.User{ID: "u", Role: "member"}, "host-1", "15m")
	if err != nil || len(second.Points) != len(first.Points) {
		t.Fatalf("cached trends = %#v, %v", second, err)
	}
	if got := queries.Load(); got != 5 {
		t.Fatalf("expected five fixed metric queries with second request cached, got %d", got)
	}
}

func TestTargetRegistryWritesOnlyManagedTargets(t *testing.T) {
	registry, err := NewTargetRegistry(t.TempDir() + "/targets.json")
	if err != nil {
		t.Fatal(err)
	}
	host := hosts.Host{ID: "host-1", Name: "web", Address: "192.168.64.125", SSHPort: 22}
	if err = registry.Register(host, CollectionDirect, 9100); err != nil {
		t.Fatal(err)
	}
	if err = registry.Register(host, CollectionAgent, 9100); err != nil {
		t.Fatal(err)
	}
	if len(registry.targets[host.ID].Targets) != 0 {
		t.Fatal("agent mode must not expose exporter port")
	}
	if err = registry.Unregister("host-1"); err != nil {
		t.Fatal(err)
	}
	if err = registry.Unregister("external"); err != nil {
		t.Fatal(err)
	}
}

func TestObservabilitySummaryLeavesOutHiddenHosts(t *testing.T) {
	now := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	service := NewObservabilityService(observabilityHosts{items: []hosts.Host{{ID: "web", Name: "Web", Address: "10.0.0.1", Enabled: true}, {ID: "drill", Name: "drill-x", Address: "10.0.0.9", Enabled: true}}}, observabilityCollector{
		samples: map[string]Sample{"web": {CapturedAt: now, CPU: CPUSample{Usage: 5}}},
		errors:  map[string]error{"drill": errors.New("connection refused")},
	}, nil)
	service.Now = func() time.Time { return now }
	service.Hidden = func(hostID string) bool { return hostID == "drill" }
	result, err := service.Summary(context.Background(), hosts.User{ID: "u", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Hosts.Total != 1 || result.Hosts.Offline != 0 || len(result.Hosts.Items) != 1 || result.Hosts.Items[0].HostID != "web" {
		t.Fatalf("hosts = %#v", result.Hosts)
	}
}
