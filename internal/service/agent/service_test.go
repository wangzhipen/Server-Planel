package agent

import (
	"context"
	"errors"
	"testing"

	agentmodel "github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
	hostoperations "github.com/dapenginfo/server-panel-v4/internal/operations"
)

type fakeAccess struct{}

func (fakeAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	if hostID == "denied" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: hostID}, nil
}

type matrixAccess struct{ host hosts.Host }

func (f matrixAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	if hostID == "denied" {
		return hosts.Host{}, hosts.ErrDenied
	}
	host := f.host
	host.ID = hostID
	return host, nil
}

type fakeAgents struct{}

func (fakeAgents) ByHost(context.Context, string) (agentmodel.Record, error) {
	return agentmodel.Record{AgentID: "agent-1", HostID: "host-1", Version: "8.1.0", Status: "online", Identity: protocol.Identity{OS: "Linux", OSVersion: "24.04", Kernel: "6.8", Architecture: "amd64", Capabilities: []string{"inventory"}}}, nil
}

type offlineAgents struct{}

func (offlineAgents) ByHost(context.Context, string) (agentmodel.Record, error) {
	return agentmodel.Record{AgentID: "agent-offline", Status: "offline"}, nil
}

type offlineAccess struct{}

func (offlineAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	return hosts.Host{ID: hostID, ConnectionMode: "agent", Enabled: true}, nil
}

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
	if !containsCapability(result.Agent.Capabilities, "system.info") || containsCapability(result.Agent.Capabilities, "software.list") {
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

func TestCapabilityMatrixDoesNotAdvertiseUnconfirmedAgentOrDirectFeatures(t *testing.T) {
	agentService := NewService(matrixAccess{host: hosts.Host{ConnectionMode: "agent", Enabled: true}}, fakeAgents{}, nil)
	result, err := agentService.Capabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-agent")
	if err != nil {
		t.Fatal(err)
	}
	if got := matrixStatus(result.CapabilityMatrix, "inventory"); got != "SUPPORTED" {
		t.Fatalf("agent inventory status=%q matrix=%#v", got, result.CapabilityMatrix)
	}
	if got := matrixStatus(result.CapabilityMatrix, "terminal"); got != "NOT_SUPPORTED" {
		t.Fatalf("unadvertised terminal status=%q matrix=%#v", got, result.CapabilityMatrix)
	}

	directService := NewService(matrixAccess{host: hosts.Host{ConnectionMode: "direct", Enabled: true}}, fakeAgents{}, nil, Options{DirectCapabilities: []string{"terminal"}})
	direct, err := directService.Capabilities(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-direct")
	if err != nil {
		t.Fatal(err)
	}
	if got := matrixStatus(direct.CapabilityMatrix, "terminal"); got != "SUPPORTED" {
		t.Fatalf("configured direct terminal status=%q matrix=%#v", got, direct.CapabilityMatrix)
	}
	if got := matrixStatus(direct.CapabilityMatrix, "docker"); got != "REQUIRES_DIRECT_SSH" {
		t.Fatalf("unconfigured direct docker status=%q matrix=%#v", got, direct.CapabilityMatrix)
	}
}

func matrixStatus(values []Capability, name string) string {
	for _, value := range values {
		if value.Name == name {
			return value.Status
		}
	}
	return ""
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

func TestListServicesReturnsUnavailableBeforeOpeningOfflineAgent(t *testing.T) {
	service := NewService(offlineAccess{}, offlineAgents{}, nil, Options{Operations: &fakeOperations{}})
	services, err := service.ListServices(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "host-offline")
	if !errors.Is(err, hostoperations.ErrUnavailable) {
		t.Fatalf("offline services error=%v, want ErrUnavailable", err)
	}
	if services != nil {
		t.Fatalf("offline services=%#v, want nil", services)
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
