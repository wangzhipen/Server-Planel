package appcenter

import (
	"context"
	"strings"
	"testing"

	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestComposeRendererUsesInstanceBindingsAndSecretOnlyAtRenderTime(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	vault := NewMemorySecretVault()
	instance, err := instances.Create(ctx, AppInstance{
		ID: "app-instance-1", TemplateID: "postgresql", TemplateVersion: "16", Name: "Database", HostID: "host-1",
		Status: InstanceInstalling, RuntimeType: "docker-compose", DeploymentTaskID: "task-1",
		Ports:   []PortBinding{{Name: "postgres", Protocol: "tcp", ContainerPort: 5432, HostPort: 25432}},
		Volumes: []VolumeBinding{{Name: "data", ContainerPath: "/var/lib/postgresql/data", HostPath: "/opt/server-panel/apps/postgresql/custom", Persistent: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = instances.SaveConfig(ctx, instance.ID, "database", "panel", false); err != nil {
		t.Fatal(err)
	}
	if err = instances.SaveConfig(ctx, instance.ID, "user", "panel", false); err != nil {
		t.Fatal(err)
	}
	if err = instances.SaveConfig(ctx, instance.ID, "password", nil, true); err != nil {
		t.Fatal(err)
	}
	if err = vault.Put(ctx, instance.ID, "password", "render-only-secret"); err != nil {
		t.Fatal(err)
	}
	manifest, ok := coredeployment.Find("app-postgresql")
	if !ok {
		t.Fatal("postgres deployment manifest missing")
	}
	rendered, err := NewComposeRenderer(NewOfficialTemplateRepository(), instances, vault).ComposePayload(ctx, hosts.User{}, hosts.Host{ID: "host-1"}, manifest, "task-1")
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	for _, expected := range []string{"25432:5432", "/opt/server-panel/apps/postgresql/custom:/var/lib/postgresql/data", "POSTGRES_PASSWORD: render-only-secret", "com.serverpanel.app-instance-id: app-instance-1"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("rendered compose missing %q:\n%s", expected, text)
		}
	}
	public, err := instances.LoadConfig(ctx, instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, exposed := public.Values["password"]; exposed {
		t.Fatal("password entered public configuration")
	}
}

func TestComposeRendererRejectsTaskHostMismatch(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	if _, err := instances.Create(ctx, AppInstance{ID: "app-instance-2", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "host-1", Status: InstanceInstalling, DeploymentTaskID: "task-2"}); err != nil {
		t.Fatal(err)
	}
	manifest, _ := coredeployment.Find("app-nginx")
	_, err := NewComposeRenderer(NewOfficialTemplateRepository(), instances, nil).ComposePayload(ctx, hosts.User{}, hosts.Host{ID: "host-2"}, manifest, "task-2")
	if err != ErrConflict {
		t.Fatalf("expected host mismatch conflict, got %v", err)
	}
}

func TestComposeRendererHealthProbeUsesConfiguredHostPort(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	if _, err := instances.Create(ctx, AppInstance{
		ID: "app-instance-health", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "host-1",
		Status: InstanceInstalling, RuntimeType: "docker-compose", DeploymentTaskID: "task-health",
		Ports: []PortBinding{{Name: "http", Protocol: "tcp", ContainerPort: 80, HostPort: 38127}},
	}); err != nil {
		t.Fatal(err)
	}
	manifest, _ := coredeployment.Find("app-nginx")
	probes, err := NewComposeRenderer(NewOfficialTemplateRepository(), instances, nil).ComposeHealthProbes(ctx, hosts.User{}, hosts.Host{ID: "host-1"}, manifest, "task-health")
	if err != nil {
		t.Fatal(err)
	}
	if len(probes) != 1 || probes[0].URL != "http://127.0.0.1:38127/" || probes[0].Type != "http" {
		t.Fatalf("health probe ignored the instance's configured port: %+v", probes)
	}
}

func TestComposeRendererKeepsComposeV1CompatibleDocument(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	if _, err := instances.Create(ctx, AppInstance{ID: "app-instance-v1", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "host-1", Status: InstanceInstalling, DeploymentTaskID: "task-v1", ComposeProject: "panel-nginx-app-instance-v1"}); err != nil {
		t.Fatal(err)
	}
	manifest, ok := coredeployment.Find("app-nginx")
	if !ok {
		t.Fatal("nginx deployment manifest missing")
	}
	rendered, err := NewComposeRenderer(NewOfficialTemplateRepository(), instances, nil).ComposePayload(ctx, hosts.User{}, hosts.Host{ID: "host-1"}, manifest, "task-v1")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rendered), "\nname:") {
		t.Fatalf("Compose v1 incompatible top-level name was emitted:\n%s", rendered)
	}
	if !strings.Contains(string(rendered), "version: \"3.3\"") {
		t.Fatalf("Compose v1 schema version was not emitted:\n%s", rendered)
	}
}
