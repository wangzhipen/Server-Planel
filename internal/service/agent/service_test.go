package agent

import (
	"context"
	"database/sql"
	"testing"

	agentmodel "github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
	softwareservice "github.com/dapenginfo/server-panel-v4/internal/software"
)

type fakeAccess struct{}

func (fakeAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	if hostID == "denied" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: hostID}, nil
}

type fakeAgents struct{}

func (fakeAgents) ByHost(context.Context, string) (agentmodel.Record, error) {
	return agentmodel.Record{AgentID: "agent-1", HostID: "host-1", Version: "8.1.0", Status: "online", Identity: protocol.Identity{OS: "Linux", OSVersion: "24.04", Kernel: "6.8", Architecture: "amd64", Capabilities: []string{"inventory"}}}, nil
}

type missingAgents struct{}

func (missingAgents) ByHost(context.Context, string) (agentmodel.Record, error) {
	return agentmodel.Record{}, sql.ErrNoRows
}

type directAccess struct{}

func (directAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	return hosts.Host{ID: hostID, ConnectionMode: "direct", Enabled: true}, nil
}

type fakeDirectFileAccess struct{ available bool }

func (f fakeDirectFileAccess) Available(string) bool { return f.available }

type fakeInventory struct{}

func (fakeInventory) List(context.Context, string) ([]inventory.Item, error) {
	return []inventory.Item{
		{Category: "software", Key: "docker", Value: `{"installed":true,"status":"active"}`},
		{Category: "software", Key: "nginx", Value: `{"installed":false,"status":"unavailable"}`},
		{Category: "service", Key: "nginx", Value: "inactive"},
		{Category: "cpu", Key: "model", Value: "Intel"},
		{Category: "memory", Key: "total_bytes", Value: "100"},
		{Category: "disk", Key: "/", Value: `{"mount":"/","usage":50}`},
		{Category: "network", Key: "interface:eth0", Value: `{"addresses":["192.0.2.5"]}`},
	}, nil
}

type fakeOperations struct {
	last protocol.OperationRequest
}

type fakeMonitor struct{ sample monitoring.Sample }

func (f fakeMonitor) Collect(context.Context, hosts.User, string) (monitoring.Sample, error) {
	return f.sample, nil
}

type fakeSoftwareInventory struct{}

func (fakeSoftwareInventory) Installed(context.Context, hosts.User, string) ([]softwareservice.Installation, error) {
	return []softwareservice.Installation{
		{ID: "docker", Installed: true, Version: "1.13.1", Source: "direct", ServiceStatus: "installed"},
		{ID: "nginx", Available: true, Installed: false, Source: "direct", ServiceStatus: "absent"},
	}, nil
}

type fakeAudit struct{ events []audit.Event }

func (f *fakeAudit) Record(_ context.Context, event audit.Event) error {
	f.events = append(f.events, event)
	return nil
}

func (f *fakeOperations) Run(_ context.Context, _ hosts.User, _ string, request protocol.OperationRequest) (hostoperations.Result, error) {
	f.last = request
	if request.Action == "list" {
		return hostoperations.Result{Output: "docker.service loaded active running Docker\nnginx.service loaded inactive dead Nginx\n"}, nil
	}
	return hostoperations.Result{Output: "ERROR line\nWARN line\n"}, nil
}

func TestCapabilitiesUsesAgentIdentityInventoryAndHostPermission(t *testing.T) {
	service := NewService(fakeAccess{}, fakeAgents{}, fakeInventory{})
	result, err := service.Capabilities(context.Background(), hosts.User{ID: "member", Role: "member"}, "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.HostID != "host-1" || result.Agent.Status != "online" || result.System.Kernel != "6.8" || result.System.CPUModel != "Intel" || result.System.Memory["total_bytes"] != "100" || len(result.System.Disks) != 1 || len(result.System.Network) != 1 || len(result.Software) != 2 || len(result.Services) != 1 {
		t.Fatalf("capability result = %#v", result)
	}
	if result.Software[0].Name != "docker" || !result.Software[0].Installed || result.Services[0].Name != "nginx" {
		t.Fatalf("capability details = %#v %#v", result.Software, result.Services)
	}
	if !containsCapability(result.Agent.Capabilities, "system.info") || !containsCapability(result.Agent.Capabilities, "software.list") {
		t.Fatalf("normalized capabilities = %#v", result.Agent.Capabilities)
	}
	if _, err := service.Capabilities(context.Background(), hosts.User{ID: "member", Role: "member"}, "denied"); err != hosts.ErrDenied {
		t.Fatalf("denied capability error = %v", err)
	}
}

func TestAgentCapabilityNormalizeTest(t *testing.T) {
	values := NormalizeCapabilities([]string{"monitoring", "docker_management", "monitoring"})
	for _, expected := range []string{"monitoring", "monitor.realtime", "monitor.history", "docker.read", "docker.container.manage"} {
		if !containsCapability(values, expected) {
			t.Fatalf("capability %q missing from %#v", expected, values)
		}
	}
	if containsCapability(values, "docker.write") {
		t.Fatalf("unexpected unbounded capability in %#v", values)
	}
}

func TestCapabilitiesAllowsDirectHostWithoutAgentRecord(t *testing.T) {
	service := NewService(directAccess{}, missingAgents{}, nil, Options{Operations: &fakeOperations{}, DirectCapabilities: []string{"services", "processes", "ports"}, Monitor: fakeMonitor{sample: monitoring.Sample{Hostname: "web01", OS: "Linux", Kernel: "3.10.0", Architecture: "x86_64", CPU: monitoring.CPUSample{Usage: 12, Cores: 4}, Memory: monitoring.MemorySample{TotalBytes: 2 << 30, UsedBytes: 1 << 30, AvailableBytes: 1 << 30}, Disk: []monitoring.DiskSample{{Mount: "/", Usage: 42}}, Network: []monitoring.NetworkSample{{Interface: "lo", Addresses: []string{"127.0.0.1/8"}}, {Interface: "eth0", Addresses: []string{"192.0.2.10/24"}}}}}})
	result, err := service.Capabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct-host")
	if err != nil {
		t.Fatalf("direct host without agent should remain readable: %v", err)
	}
	if result.HostID != "direct-host" || result.Agent.Status != "online" || result.Agent.Version != "direct" || result.System.Hostname != "web01" || result.System.Kernel != "3.10.0" || result.System.CPUModel == "" || result.System.Memory["total"] == "" || len(result.System.Disks) != 1 || len(result.System.IPs) != 1 || result.System.IPs[0] != "192.0.2.10/24" {
		t.Fatalf("unexpected direct capability result: %#v", result)
	}
	for _, name := range []string{"services", "processes", "ports"} {
		for _, capability := range result.CapabilityMatrix {
			if capability.Name == name && capability.Status != "SUPPORTED" {
				t.Fatalf("direct capability %s was not advertised: %#v", name, capability)
			}
		}
	}
}

type formerAgent struct{ calls int }

func (a *formerAgent) ByHost(context.Context, string) (agentmodel.Record, error) {
	a.calls++
	return agentmodel.Record{AgentID: "retired", Version: "8.1.0", Status: "offline", Identity: protocol.Identity{Hostname: "old-agent"}}, nil
}

func TestDirectCapabilitiesIgnorePreviousAgent(t *testing.T) {
	previous := &formerAgent{}
	service := NewService(directAccess{}, previous, fakeInventory{}, Options{
		Monitor:          fakeMonitor{sample: monitoring.Sample{Hostname: "live-ssh", OS: "Linux"}},
		Software:         fakeSoftwareInventory{},
		DirectFileAccess: fakeDirectFileAccess{available: true},
	})
	result, err := service.Capabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct-host")
	if err != nil {
		t.Fatal(err)
	}
	if previous.calls != 0 || result.Agent.Status != "online" || result.Agent.Version != "direct" || result.Agent.AgentID != "" || result.System.Hostname != "live-ssh" {
		t.Errorf("direct probe replaced by old Agent, lookups=%d status=%+v hostname=%q", previous.calls, result.Agent, result.System.Hostname)
	}
	if len(result.Services) != 0 || len(result.Software) != 2 || result.Software[1].Status != "absent" || result.Software[1].Source != "direct" {
		t.Errorf("stale inventory on direct connection: software=%v services=%v", result.Software, result.Services)
	}
}

func TestDirectFilesCapabilityRequiresConfiguredServerRoots(t *testing.T) {
	for _, test := range []struct {
		name      string
		available bool
		status    string
		reason    string
	}{
		{name: "roots missing", status: "NOT_SUPPORTED", reason: "server-owned Direct SFTP roots are not configured"},
		{name: "roots configured", available: true, status: "SUPPORTED", reason: "direct executor is configured"},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := NewService(directAccess{}, missingAgents{}, nil, Options{
				DirectFileAccess: fakeDirectFileAccess{available: test.available},
				Monitor:          fakeMonitor{sample: monitoring.Sample{OS: "Linux"}},
			})
			result, err := service.Capabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct-host")
			if err != nil {
				t.Fatalf("direct capabilities error: %v", err)
			}
			for _, capability := range result.CapabilityMatrix {
				if capability.Name == "files" {
					if capability.Status != test.status || capability.Reason != test.reason {
						t.Fatalf("Files capability = %#v", capability)
					}
					return
				}
			}
			t.Fatal("Files capability was absent")
		})
	}
}

func TestApplySystemInventoryPreservesDirectSampleWhenInventoryIsEmpty(t *testing.T) {
	system := SystemInfo{Memory: map[string]string{"total": "2.0 GiB"}, Disks: []map[string]any{{"mountpoint": "/"}}, Network: []map[string]any{{"interface": "eth0"}}}
	applySystemInventory(&system, nil)
	if system.Memory["total"] == "" || len(system.Disks) != 1 || len(system.Network) != 1 {
		t.Fatalf("direct sample was cleared by empty inventory: %#v", system)
	}
}

func TestCapabilitiesUsesDirectSoftwareInventoryWhenAgentInventoryIsEmpty(t *testing.T) {
	service := NewService(directAccess{}, missingAgents{}, fakeInventoryEmpty{}, Options{
		Monitor:  fakeMonitor{sample: monitoring.Sample{OS: "Linux"}},
		Software: fakeSoftwareInventory{},
	})
	result, err := service.Capabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "direct-host")
	if err != nil {
		t.Fatalf("direct capabilities error: %v", err)
	}
	if len(result.Software) != 2 || result.Software[0].Name != "docker" || !result.Software[0].Installed || result.Software[1].Status != "absent" {
		t.Fatalf("direct software capabilities = %#v", result.Software)
	}
}

type fakeInventoryEmpty struct{}

func (fakeInventoryEmpty) List(context.Context, string) ([]inventory.Item, error) {
	return nil, nil
}

func TestAgentCapabilityPermissionTest(t *testing.T) {
	service := NewService(fakeAccess{}, nil, nil, Options{Operations: &fakeOperations{}})
	member, err := service.ListServices(context.Background(), hosts.User{ID: "member", Role: "member"}, "host-1")
	if err != nil || len(member) != 2 {
		t.Fatalf("member services=%#v err=%v", member, err)
	}
	for _, item := range member {
		if item.CanStart || item.CanStop || item.CanRestart || item.CanReload || item.CanEnable || item.CanDisable || item.RestartRequiresConfirm {
			t.Fatalf("member mutation permission leaked into capability response: %#v", item)
		}
	}
	admin, err := service.ListServices(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-1")
	if err != nil || !admin[0].CanRestart {
		t.Fatalf("admin services=%#v err=%v", admin, err)
	}
}

func containsCapability(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}

func TestServiceWorkflowUsesBoundedOperationsAndAdminConfirmation(t *testing.T) {
	operations := &fakeOperations{}
	service := NewService(fakeAccess{}, nil, nil, Options{Operations: operations})
	items, err := service.ListServices(context.Background(), hosts.User{ID: "member", Role: "member"}, "host-1")
	if err != nil || len(items) != 2 || items[0].Name != "docker" || items[1].Status != "inactive" {
		t.Fatalf("services=%#v err=%v", items, err)
	}
	lines, err := service.ServiceLogs(context.Background(), hosts.User{ID: "member", Role: "member"}, "host-1", "nginx")
	if err != nil || len(lines) != 2 || operations.last.Action != "logs" || operations.last.Name != "nginx" {
		t.Fatalf("logs=%#v request=%#v err=%v", lines, operations.last, err)
	}
	if err := service.RestartService(context.Background(), hosts.User{ID: "member", Role: "member"}, "host-1", "nginx", true); err != hosts.ErrDenied {
		t.Fatalf("member restart error=%v", err)
	}
	if err := service.RestartService(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-1", "nginx", false); err != hostoperations.ErrConfirmation {
		t.Fatalf("unconfirmed restart error=%v", err)
	}
	if err := service.RestartService(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-1", "nginx", true); err != nil || operations.last.Action != "restart" || !operations.last.Confirm {
		t.Fatalf("confirmed restart request=%#v err=%v", operations.last, err)
	}
}

func TestServiceActionUsesClosedVocabularyAndAuditsMutation(t *testing.T) {
	operations := &fakeOperations{}
	recorder := &fakeAudit{}
	service := NewService(fakeAccess{}, nil, nil, Options{Operations: operations, Audit: recorder})
	admin := hosts.User{ID: "admin", Role: "admin"}
	for _, action := range []string{"start", "stop", "restart", "reload", "enable", "disable"} {
		if err := service.ServiceAction(context.Background(), admin, "host-1", "nginx", action, true); err != nil {
			t.Fatalf("action %s error=%v", action, err)
		}
		if operations.last.Action != action || !operations.last.Confirm {
			t.Fatalf("operation=%#v", operations.last)
		}
	}
	if len(recorder.events) != 6 || recorder.events[0].Action != "service.start" || recorder.events[5].Action != "service.disable" {
		t.Fatalf("audit events=%#v", recorder.events)
	}
	if err := service.ServiceAction(context.Background(), admin, "host-1", "nginx", "format", true); err != hostoperations.ErrInvalidRequest {
		t.Fatalf("unsupported action error=%v", err)
	}
	if err := service.ServiceAction(context.Background(), admin, "host-1", "unknown", "start", true); err != hosts.ErrDenied {
		t.Fatalf("unsupported service capability error=%v", err)
	}
	if err := service.ServiceAction(context.Background(), admin, "host-1", "mysql", "start", true); err != hosts.ErrDenied {
		t.Fatalf("missing agent capability error=%v", err)
	}
}
