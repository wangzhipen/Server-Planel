package monitoring

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type deploymentRunnerStub struct{ task string }

func (r deploymentRunnerStub) StartMonitoring(_ context.Context, _ hosts.User, _ hosts.Host, _ Component) (string, error) {
	return r.task, nil
}

type deploymentAuditRecorder struct{ events []audit.Event }

func (r *deploymentAuditRecorder) Record(_ context.Context, event audit.Event) error {
	r.events = append(r.events, event)
	return nil
}

type environmentInspectorStub struct {
	snapshot EnvironmentSnapshot
	err      error
}

func (s environmentInspectorStub) Inspect(context.Context, hosts.User, hosts.Host) (EnvironmentSnapshot, error) {
	return s.snapshot, s.err
}

func TestMonitoringDeploymentPreflightValidatesPortAndEnableUsesDeploymentEngineSeam(t *testing.T) {
	host := hosts.Host{ID: "host-1", Name: "web", Address: "192.168.64.125", Enabled: true}
	service := NewMonitoringDeploymentService(observabilityHosts{items: []hosts.Host{host}}, deploymentRunnerStub{task: "task-1"})
	auditRecorder := &deploymentAuditRecorder{}
	service.Audit = auditRecorder
	registry, err := NewTargetRegistry(t.TempDir() + "/targets.json")
	if err != nil {
		t.Fatal(err)
	}
	service.Targets = registry
	preflight, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID, PreflightOptions{Port: 9100, Mode: CollectionDirect})
	if err != nil || !preflight.Ready {
		t.Fatalf("preflight = %#v, %v", preflight, err)
	}
	status, err := service.Enable(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID, ComponentNodeExporter, PreflightOptions{Port: 9100, Mode: CollectionDirect})
	if err != nil {
		t.Fatal(err)
	}
	if status.TaskID != "task-1" || status.State != ComponentInstalling {
		t.Fatalf("status = %#v", status)
	}
	if len(auditRecorder.events) != 2 || auditRecorder.events[0].Action != "monitoring.enable" || auditRecorder.events[1].Action != "monitoring.install" {
		t.Fatalf("monitoring audit events = %#v", auditRecorder.events)
	}
	if len(registry.targets[host.ID].Targets) != 1 {
		t.Fatalf("direct target was not registered: %#v", registry.targets)
	}
	if _, err = service.Disable(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "unknown", ComponentNodeExporter); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("disable must authorize host, got %v", err)
	}
	if _, err = service.Disable(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID, ComponentNodeExporter); err != nil {
		t.Fatal(err)
	}
	if _, exists := registry.targets[host.ID]; exists {
		t.Fatal("disabled target must be removed")
	}
	if _, err = service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID, PreflightOptions{Port: -1}); err == nil {
		t.Fatal("invalid port must fail")
	}
}

func TestDisablingCAdvisorDoesNotRemoveNodeExporterTarget(t *testing.T) {
	host := hosts.Host{ID: "host-1", Name: "web", Address: "192.168.64.125", OS: "Ubuntu 24.04", Enabled: true}
	service := NewMonitoringDeploymentService(observabilityHosts{items: []hosts.Host{host}}, deploymentRunnerStub{task: "task-1"})
	registry, err := NewTargetRegistry(t.TempDir() + "/targets.json")
	if err != nil {
		t.Fatal(err)
	}
	service.Targets = registry
	admin := hosts.User{ID: "admin", Role: "admin"}
	if _, err = service.Enable(context.Background(), admin, host.ID, ComponentNodeExporter, PreflightOptions{Mode: CollectionDirect, Port: 9100}); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Disable(context.Background(), admin, host.ID, ComponentCAdvisor); err != nil {
		t.Fatal(err)
	}
	if _, exists := registry.targets[host.ID]; !exists {
		t.Fatal("disabling optional cAdvisor must not remove the shared node exporter target")
	}
	if _, err = service.Disable(context.Background(), admin, host.ID, ComponentNodeExporter); err != nil {
		t.Fatal(err)
	}
	if _, exists := registry.targets[host.ID]; exists {
		t.Fatal("disabling node exporter must remove its managed target")
	}
}

func TestMonitoringPreflightAcceptsSupportedLinuxDistributions(t *testing.T) {
	for _, value := range []string{"Ubuntu 24.04", "Debian 12", "Rocky Linux 9", "Alibaba Cloud Linux 3", "linux"} {
		if !supportedLinuxOS(value) {
			t.Fatalf("%q should be a supported Linux target", value)
		}
	}
	for _, value := range []string{"Windows Server 2022", "FreeBSD 14", ""} {
		if supportedLinuxOS(value) {
			t.Fatalf("%q should not be treated as a known Linux distribution", value)
		}
	}
}

func TestMonitoringPreflightBlocksPublicDirectTarget(t *testing.T) {
	host := hosts.Host{ID: "public-host", Name: "web", Address: "8.8.8.8", OS: "Ubuntu 24.04", Enabled: true}
	service := NewMonitoringDeploymentService(observabilityHosts{items: []hosts.Host{host}}, deploymentRunnerStub{task: "task-1"})
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID, PreflightOptions{Mode: CollectionDirect, Port: 9100})
	if err != nil {
		t.Fatal(err)
	}
	if result.Ready || result.Status != "blocked" {
		t.Fatalf("public direct target must be blocked: %#v", result)
	}
}

func TestMonitoringPreflightBlocksUnsafeAgentEnvironment(t *testing.T) {
	host := hosts.Host{ID: "unsafe-host", Name: "web", Address: "192.168.64.125", OS: "Ubuntu 24.04", Enabled: true}
	service := NewMonitoringDeploymentService(observabilityHosts{items: []hosts.Host{host}}, deploymentRunnerStub{task: "task-1"})
	service.Environment = environmentInspectorStub{snapshot: EnvironmentSnapshot{
		Architecture:    "mips64",
		SystemdKnown:    true,
		Systemd:         false,
		OnlineKnown:     true,
		Online:          false,
		DiskBytes:       128 << 20,
		DockerInstalled: false,
		DockerRunning:   false,
		Ports:           []int{9100},
	}}
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, host.ID, PreflightOptions{Mode: CollectionAgent, Port: 9100, EnableCAdvisor: true})
	if err != nil {
		t.Fatal(err)
	}
	if result.Ready || result.Status != "blocked" {
		t.Fatalf("unsafe agent environment must be blocked: %#v", result)
	}
	if len(result.Checks) < 7 {
		t.Fatalf("preflight should report each unsafe condition: %#v", result.Checks)
	}
	for _, check := range result.Checks {
		if check.Status == "blocked" {
			return
		}
	}
	t.Fatalf("preflight did not include a blocked check: %#v", result.Checks)
}
