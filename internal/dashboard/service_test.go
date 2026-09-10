package dashboard

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
)

type fakeAgents struct{ records map[string]agent.Record }

func (f fakeAgents) ByHost(_ context.Context, hostID string) (agent.Record, error) {
	return f.records[hostID], nil
}

type fakeMonitor struct{}

func (fakeMonitor) Collect(_ context.Context, _ hosts.User, hostID string) (monitoring.Sample, error) {
	return monitoring.Sample{Hostname: hostID, CPU: monitoring.CPUSample{Usage: 20}, Memory: monitoring.MemorySample{Usage: 40}, Disk: []monitoring.DiskSample{{Usage: 60}}}, nil
}

type countingMonitor struct{ calls int }

func (m *countingMonitor) Collect(_ context.Context, _ hosts.User, hostID string) (monitoring.Sample, error) {
	m.calls++
	return monitoring.Sample{Hostname: hostID}, nil
}

type fakeTransfers struct{}

func (fakeTransfers) List(_ context.Context, _ string, _ transfer.Status) ([]transfer.Task, error) {
	return []transfer.Task{{Status: transfer.Running}, {Status: transfer.Failed}, {Status: transfer.Interrupted}}, nil
}

func TestSnapshotAggregatesOnlyAuthorizedHostsAndLiveSignals(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "win", Name: "Windows", Address: "192.0.2.10", OS: "windows", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.11", OS: "linux", ConnectionMode: "direct", Enabled: true},
		hosts.Host{ID: "hidden", Name: "Hidden", Address: "192.0.2.12", OS: "linux", ConnectionMode: "agent", Enabled: true},
	)
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"win", "linux"}})
	now := time.Date(2026, 8, 17, 12, 0, 0, 0, time.UTC)
	service := &Service{Hosts: access, Agents: fakeAgents{records: map[string]agent.Record{"win": {AgentID: "agent-win", HostID: "win", Status: "online", Version: "1.2", Identity: protocol.Identity{OS: "windows"}}}}, Monitor: fakeMonitor{}, Transfers: fakeTransfers{}, Now: func() time.Time { return now }}
	snapshot, err := service.Snapshot(context.Background(), hosts.User{ID: "member", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Hosts.Total != 2 || snapshot.Hosts.Online != 2 || snapshot.Hosts.Agent != 1 || snapshot.Hosts.Direct != 1 || snapshot.Hosts.Windows != 1 || snapshot.Hosts.Linux != 1 {
		t.Fatalf("host aggregate = %#v", snapshot.Hosts)
	}
	if snapshot.Monitoring.HostsReporting != 2 || snapshot.Monitoring.CPUUsage != 20 || snapshot.Transfers.Active != 1 || snapshot.Transfers.Failed != 1 || snapshot.Transfers.Interrupted != 1 {
		t.Fatalf("dashboard aggregate = %#v", snapshot)
	}
	if len(snapshot.HostDetails) != 2 || snapshot.HostDetails[0].ID == "hidden" || snapshot.CapturedAt != now {
		t.Fatalf("host details = %#v", snapshot.HostDetails)
	}
	if snapshot.Health.Score <= 0 || snapshot.Health.Status == "" || !snapshot.Health.AISuggestion.Enabled {
		t.Fatalf("health summary = %#v", snapshot.Health)
	}
}

func TestHealthSummaryRaisesReadOnlyOperationsRisks(t *testing.T) {
	snapshot := Snapshot{
		Hosts:      HostAggregate{Total: 2, Offline: 1, Unknown: 1},
		Monitoring: MetricAggregate{HostsReporting: 2, CPUUsage: 92, MemoryUsage: 88, DiskUsage: 91},
	}
	applyHealthSummary(&snapshot)
	if snapshot.Health.Score >= 70 || snapshot.Health.Status != "critical" || len(snapshot.Health.Risks) < 3 {
		t.Fatalf("health risk summary = %#v", snapshot.Health)
	}
	if !snapshot.Health.AISuggestion.ReadOnly || snapshot.Health.AISuggestion.Kind != "host" {
		t.Fatalf("AI suggestion = %#v", snapshot.Health.AISuggestion)
	}
}

func TestSnapshotDoesNotClaimDirectHostOnlineWithoutSignal(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "linux", Name: "Linux", Address: "192.0.2.11", OS: "linux", ConnectionMode: "direct", Enabled: true})
	service := &Service{Hosts: hosts.NewAccessResolver(repository, nil)}
	snapshot, err := service.Snapshot(context.Background(), hosts.User{ID: "admin", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.Hosts.Online != 0 || snapshot.Hosts.Unknown != 1 || snapshot.HostDetails[0].Status != "unknown" {
		t.Fatalf("direct host status = %#v", snapshot.Hosts)
	}
}

func TestSnapshotSkipsRemoteFanoutForLargeEstates(t *testing.T) {
	items := make([]hosts.Host, 0, 500)
	for index := 0; index < 500; index++ {
		items = append(items, hosts.Host{ID: fmt.Sprintf("host-%d", index), Name: "host", ConnectionMode: "direct", Enabled: true})
	}
	monitor := &countingMonitor{}
	service := &Service{Hosts: hosts.NewAccessResolver(hosts.NewMemoryRepository(items...), nil), Monitor: monitor}
	snapshot, err := service.Snapshot(context.Background(), hosts.User{ID: "admin", Role: "admin"})
	if err != nil || snapshot.Hosts.Total != 500 || !snapshot.RemoteRefreshSkipped || monitor.calls != 0 {
		t.Fatalf("large dashboard snapshot=%#v monitorCalls=%d err=%v", snapshot, monitor.calls, err)
	}
}

func TestApplyInventoryPopulatesHostOverviewFacts(t *testing.T) {
	detail := HostDetail{}
	applyInventory(&detail, []inventory.Item{
		{Category: "system", Key: "kernel", Value: "6.8.0"},
		{Category: "system", Key: "uptime", Value: "3 days"},
		{Category: "cpu", Key: "load", Value: "1.25 0.90 0.70"},
		{Category: "network", Key: "interface:eth0", Value: `{"bytesPerSecond":42}`},
	})
	if detail.Kernel != "6.8.0" || detail.Uptime != "3 days" || detail.Load != 1.25 || detail.Network != 42 {
		t.Fatalf("inventory overview = %#v", detail)
	}
}
