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

func TestComposeRendererProtectsRedisWithItsPassword(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	vault := NewMemorySecretVault()
	if _, err := instances.Create(ctx, AppInstance{
		ID: "app-redis-1", TemplateID: "redis", TemplateVersion: "7.4", HostID: "host-1",
		Status: InstanceInstalling, RuntimeType: "docker-compose", DeploymentTaskID: "task-redis",
		Ports:   []PortBinding{{Name: "redis", Protocol: "tcp", ContainerPort: 6379, HostPort: 16379}},
		Volumes: []VolumeBinding{{Name: "data", ContainerPath: "/data", HostPath: "/opt/server-panel/apps/redis/data", Persistent: true}},
	}); err != nil {
		t.Fatal(err)
	}
	manifest, ok := coredeployment.Find("app-redis")
	if !ok {
		t.Fatal("redis deployment manifest missing")
	}
	render := func() string {
		t.Helper()
		rendered, err := NewComposeRenderer(NewOfficialTemplateRepository(), instances, vault).ComposePayload(ctx, hosts.User{}, hosts.Host{ID: "host-1"}, manifest, "task-redis")
		if err != nil {
			t.Fatal(err)
		}
		return string(rendered)
	}
	if text := render(); strings.Contains(text, "requirepass") {
		t.Fatalf("an instance from before the password field changed:\n%s", text)
	}
	if err := instances.SaveConfig(ctx, "app-redis-1", "password", nil, true); err != nil {
		t.Fatal(err)
	}
	if err := vault.Put(ctx, "app-redis-1", "password", "render-only-secret"); err != nil {
		t.Fatal(err)
	}
	if text := render(); !strings.Contains(text, "--requirepass") || !strings.Contains(text, "render-only-secret") {
		t.Fatalf("redis started without its password:\n%s", text)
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

func TestComposeRendererAllowsOnlyTheDirectInstanceHomeDataRoot(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	if _, err := instances.Create(ctx, AppInstance{
		ID: "acceptance-one", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: InstanceInstalling, RuntimeType: "docker-compose", DeploymentTaskID: "task-direct",
		Volumes: []VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", HostPath: "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one/html", Persistent: true}},
	}); err != nil {
		t.Fatal(err)
	}
	manifest, _ := coredeployment.Find("app-nginx")
	renderer := NewComposeRenderer(NewOfficialTemplateRepository(), instances, nil)
	renderer.ManagedApplicationRoot = func(_ context.Context, user hosts.User, host hosts.Host, templateID, instanceID string) (string, error) {
		if user.ID != "admin" || host.ID != "direct-host" || templateID != "nginx" || instanceID != "acceptance-one" {
			t.Fatalf("managed-root resolver received wrong scope: %q %+v %q %q", user.ID, host, templateID, instanceID)
		}
		return "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one", nil
	}
	rendered, err := renderer.ComposePayload(ctx, hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, "task-direct")
	if err != nil {
		t.Fatalf("per-instance authenticated home root rejected: %v", err)
	}
	if !strings.Contains(string(rendered), "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one/html:/usr/share/nginx/html") {
		t.Fatalf("rendered compose lost the per-instance data path:\n%s", rendered)
	}

	instance, err := instances.Get(ctx, "acceptance-one")
	if err != nil {
		t.Fatal(err)
	}
	instance.Volumes[0].HostPath = "/home/ubuntu/.local/share/server-panel/apps/nginx/other-instance/html"
	if _, err = instances.Update(ctx, instance); err != nil {
		t.Fatal(err)
	}
	if _, err = renderer.ComposePayload(ctx, hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, "task-direct"); err == nil {
		t.Fatal("renderer accepted another instance's home data directory")
	}
}

func TestComposeRendererUsesBrokerPrivateDataMountWithoutHostPath(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	if _, err := instances.Create(ctx, AppInstance{
		ID: "instance-broker-data", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: InstanceInstalling, RuntimeType: "docker-compose", DeploymentTaskID: "task-broker-data",
		Volumes: []VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: VolumeStorageBrokerProject}},
	}); err != nil {
		t.Fatal(err)
	}
	manifest, _ := coredeployment.Find("app-nginx")
	renderer := NewComposeRenderer(NewOfficialTemplateRepository(), instances, nil)
	rendered, err := renderer.ComposePayload(ctx, hosts.User{}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, "task-broker-data")
	if err != nil {
		t.Fatal(err)
	}
	text := string(rendered)
	if !strings.Contains(text, "./files:/usr/share/nginx/html:ro") || strings.Contains(text, "./data:/usr/share/nginx/html") || strings.Contains(text, "/home/") || strings.Contains(text, "/opt/server-panel/apps/") {
		t.Fatalf("broker project did not mount immutable website files read-only:\n%s", text)
	}
}

func TestComposeRendererPreservesBrokerProjectResourceBounds(t *testing.T) {
	ctx := context.Background()
	instances := NewMemoryInstanceRepository()
	if _, err := instances.Create(ctx, AppInstance{
		ID: "instance-broker-resource-bounds", TemplateID: "nginx", TemplateVersion: "1.27.1", HostID: "direct-host",
		Status: InstanceInstalling, RuntimeType: "docker-compose", DeploymentTaskID: "task-broker-resource-bounds",
		Ports:   []PortBinding{{Name: "http", Protocol: "tcp", ContainerPort: 80, HostPort: 38442}},
		Volumes: []VolumeBinding{{Name: "html", ContainerPath: "/usr/share/nginx/html", Persistent: true, StorageMode: VolumeStorageBrokerProject}},
	}); err != nil {
		t.Fatal(err)
	}
	manifest, ok := coredeployment.Find("app-nginx")
	if !ok {
		t.Fatal("nginx deployment manifest missing")
	}
	rendered, err := NewComposeRenderer(NewOfficialTemplateRepository(), instances, nil).ComposePayload(ctx, hosts.User{}, hosts.Host{ID: "direct-host", ConnectionMode: "direct"}, manifest, "task-broker-resource-bounds")
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"public.ecr.aws/nginx/nginx:1.27.1", "cpus: 0.2", "mem_limit: 128m", "0.0.0.0:38442:80", "./files:/usr/share/nginx/html:ro", "/var/cache/nginx:rw,nosuid,nodev,noexec,size=16m"} {
		if !strings.Contains(string(rendered), expected) {
			t.Fatalf("broker-managed Nginx payload omitted the bounded resource or data contract %q:\n%s", expected, rendered)
		}
	}
	if strings.Contains(string(rendered), "version:") || strings.Contains(string(rendered), "labels:") {
		t.Fatalf("broker-managed payload included fields owned or rejected by the broker:\n%s", rendered)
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
