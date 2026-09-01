package monitoring

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type deploymentRunnerStub struct{ task string }

func (r deploymentRunnerStub) StartMonitoring(_ context.Context, _ hosts.User, _ hosts.Host, _ Component) (string, error) {
	return r.task, nil
}

func TestMonitoringDeploymentPreflightValidatesPortAndEnableUsesDeploymentEngineSeam(t *testing.T) {
	host := hosts.Host{ID: "host-1", Name: "web", Address: "192.168.64.125", Enabled: true}
	service := NewMonitoringDeploymentService(observabilityHosts{items: []hosts.Host{host}}, deploymentRunnerStub{task: "task-1"})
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
