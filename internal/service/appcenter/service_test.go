package appcenter

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

type appHostAccess struct{ host hosts.Host }

func (a appHostAccess) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	if id != a.host.ID {
		return hosts.Host{}, hosts.ErrDenied
	}
	return a.host, nil
}

type appDeploymentStub struct {
	env  coredeployment.Environment
	task coredeployment.Task
}

func (s appDeploymentStub) Plan(context.Context, hosts.User, string, string) (coredeployment.Manifest, coredeployment.Environment, coredeployment.PrerequisiteResult, []string, []string, error) {
	return coredeployment.Manifest{ID: "app-nginx"}, s.env, coredeployment.PrerequisiteResult{Available: true}, nil, nil, nil
}
func (s *appDeploymentStub) Create(_ context.Context, _ hosts.User, id, host string, _ bool) (coredeployment.Task, error) {
	s.task = coredeployment.Task{ID: "task-1", DeploymentID: id, HostID: host, Status: coredeployment.Pending}
	return s.task, nil
}
func (s *appDeploymentStub) Start(_ context.Context, _ hosts.User, id string) (coredeployment.Task, error) {
	s.task.ID = id
	s.task.Status = coredeployment.Checking
	return s.task, nil
}
func (s *appDeploymentStub) Get(context.Context, hosts.User, string) (coredeployment.Task, error) {
	return s.task, nil
}
func (s *appDeploymentStub) Logs(context.Context, hosts.User, string) ([]coredeployment.Log, error) {
	return nil, nil
}
func (s *appDeploymentStub) Rollback(context.Context, hosts.User, string, bool) (coredeployment.Task, error) {
	return s.task, nil
}

type appDockerStub struct{ snapshot DockerSnapshot }

func (s appDockerStub) Snapshot(context.Context, hosts.User, string) (DockerSnapshot, error) {
	return s.snapshot, nil
}
func (s appDockerStub) Logs(context.Context, hosts.User, string, string, int) ([]string, error) {
	return []string{"safe log"}, nil
}
func (s appDockerStub) Action(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error) {
	return protocol.DockerResponse{Success: true}, nil
}

type appManagedWorkspaceStub struct {
	roots []coredeployment.HostManagedRoots
	dirs  []string
}

func (s *appManagedWorkspaceStub) RemoveData(context.Context, hosts.User, string, string) error {
	return nil
}
func (s *appManagedWorkspaceStub) ManagedRoots(context.Context, hosts.User, string) (coredeployment.HostManagedRoots, error) {
	if len(s.roots) == 0 {
		return coredeployment.HostManagedRoots{}, nil
	}
	return s.roots[0], nil
}
func (s *appManagedWorkspaceStub) EnsureDirectory(_ context.Context, _ hosts.User, _ string, name string) error {
	s.dirs = append(s.dirs, name)
	return nil
}

func TestPreflightBlocksMissingCompose(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: false}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "host-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.CanInstall || result.Status != "BLOCKED" {
		t.Fatalf("preflight=%+v", result)
	}
}

func TestPreflightAllowsLiveDirectSSHHostWithDockerCompose(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{
		DirectConnection: true, OnlineKnown: true, Online: true,
		DockerInstalled: true, DockerRunning: true, ComposeAvailable: true,
		ComposeCommand: "docker compose", Architecture: "amd64",
		DiskBytes: 8 << 30, MemoryBytes: 2 << 30,
		Capabilities: []string{"docker_management", "docker_compose"},
	}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "direct-host", map[string]int{"http": 38080})
	if err != nil {
		t.Fatal(err)
	}
	if !result.CanInstall || result.Status != "PASS" {
		t.Fatalf("live Direct SSH host with Docker Compose should pass preflight: %+v", result)
	}
}

func TestPreflightExplainsDirectSSHConnectivityFailure(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DirectConnection: true, OnlineKnown: true, Online: false}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
	result, err := service.Preflight(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "nginx", "direct-host", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.CanInstall || result.Status != "BLOCKED" || len(result.Errors) == 0 || result.Errors[0] != "Direct SSH 主机当前无法连接" {
		t.Fatalf("Direct SSH failure must remain blocked with an actionable reason: %+v", result)
	}
}

func TestInstallStoresOnlySecretMetadata(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose"}}
	repository := coreapp.NewMemoryInstanceRepository()
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	instance, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "postgresql", HostID: "host-1", Values: map[string]any{"database": "panel", "user": "panel", "password": "secret-value"}, Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := instance.Configuration.Values["password"]; ok {
		t.Fatal("secret was returned in public configuration")
	}
	if len(instance.Configuration.SecretKeys) != 1 {
		t.Fatalf("configuration=%+v", instance.Configuration)
	}
}

func TestInstallClaimsDurableLeaseAfterCreatingInstance(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose"}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewSQLiteInstanceRepository(database.Database()), coreapp.NewSQLiteSecretVault(database.Database(), nil), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	if _, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "nginx", HostID: "host-1", Confirm: true}); err != nil {
		t.Fatalf("durable SQLite install failed before deployment: %v", err)
	}
	var templateCount, versionCount int
	if err := database.Database().QueryRow(`SELECT count(*) FROM app_templates WHERE id='nginx'`).Scan(&templateCount); err != nil {
		t.Fatal(err)
	}
	if err := database.Database().QueryRow(`SELECT count(*) FROM app_template_versions WHERE template_id='nginx' AND version='1.27.1'`).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if templateCount != 1 || versionCount != 1 {
		t.Fatalf("server-owned catalog registration template=%d version=%d, want one each", templateCount, versionCount)
	}
}

func TestDirectInstallUsesPerInstanceHomeDataDirectory(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", DirectConnection: true, OnlineKnown: true, Online: true}}
	workspace := &appManagedWorkspaceStub{roots: []coredeployment.HostManagedRoots{{Compose: "/home/ubuntu/.local/share/server-panel/compose", Applications: "/home/ubuntu/.local/share/server-panel/apps"}}}
	repository := coreapp.NewMemoryInstanceRepository()
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}}, deployment, appDockerStub{}, nil)
	service.Data = workspace
	instance, _, err := service.Install(context.Background(), hosts.User{ID: "admin", Role: "admin"}, InstallInput{TemplateID: "nginx", HostID: "direct-host", InstanceID: "acceptance-one", Confirm: true})
	if err != nil {
		t.Fatalf("Direct SSH install was rejected: %v", err)
	}
	want := "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one/html"
	if len(instance.Volumes) != 1 || instance.Volumes[0].HostPath != want {
		t.Fatalf("Direct application volume=%+v, want %q", instance.Volumes, want)
	}
	if len(workspace.dirs) != 1 || workspace.dirs[0] != want {
		t.Fatalf("authenticated Direct workspace did not create the owned data directory: %v", workspace.dirs)
	}
	if _, _, err := bindingsWithManagedRoot(coreapp.AppTemplate{ID: "nginx", Ports: []coreapp.PortSpec{{Name: "http", Protocol: "tcp", ContainerPort: 80, DefaultPort: 38080, Mutable: true}}, Volumes: []coreapp.VolumeSpec{{Name: "html", ContainerPath: "/usr/share/nginx/html", DefaultPath: "/opt/server-panel/apps/nginx/html", AllowedRoots: []string{"/opt/server-panel/apps"}, Persistent: true, Mutable: true}}}, nil, map[string]string{"html": "/home/ubuntu/.local/share/server-panel/apps/nginx/other/html"}, "/home/ubuntu/.local/share/server-panel/apps/nginx/acceptance-one"); err == nil {
		t.Fatal("Direct volume binding crossed into another instance's data directory")
	}
}

func TestActionRequiresConfirmation(t *testing.T) {
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{env: coredeployment.Environment{}}, appDockerStub{}, nil)
	_, _, err := service.Action(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "missing", ActionInput{Action: "restart"})
	if err != coreapp.ErrConfirmation {
		t.Fatalf("err=%v", err)
	}
}

func TestGetInstanceDoesNotDereferenceTaskDuringUninstall(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	_, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID:               "instance-uninstalling",
		TemplateID:       "nginx",
		TemplateVersion:  "1.27.1",
		HostID:           "host-1",
		Status:           coreapp.InstanceUninstalling,
		DeploymentTaskID: "task-already-removed",
		RuntimeType:      "docker-compose",
	})
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{env: coredeployment.Environment{}}, appDockerStub{}, nil)
	item, err := service.GetInstance(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "instance-uninstalling")
	if err != nil {
		t.Fatalf("uninstalling instance should remain readable after its task is gone: %v", err)
	}
	if item.Status != coreapp.InstanceUninstalling {
		t.Fatalf("status=%q", item.Status)
	}
}

func TestGetInstanceReconcilesDeploymentHistory(t *testing.T) {
	repository := coreapp.NewMemoryInstanceRepository()
	instance, err := repository.Create(context.Background(), coreapp.AppInstance{
		ID:               "instance-history",
		TemplateID:       "nginx",
		TemplateVersion:  "1.27.1",
		HostID:           "host-1",
		Status:           coreapp.InstanceInstalling,
		DeploymentTaskID: "task-completed",
		RuntimeType:      "docker-compose",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repository.AddDeployment(context.Background(), coreapp.AppDeployment{InstanceID: instance.ID, TaskID: "task-completed", Operation: "install", Status: string(coredeployment.Checking)}); err != nil {
		t.Fatal(err)
	}
	deployment := &appDeploymentStub{env: coredeployment.Environment{}, task: coredeployment.Task{ID: "task-completed", Status: coredeployment.Completed}}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	if _, err = service.GetInstance(context.Background(), hosts.User{ID: "admin", Role: "admin"}, instance.ID); err != nil {
		t.Fatal(err)
	}
	history, err := repository.ListDeployments(context.Background(), instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 || history[0].Status != string(coredeployment.Completed) {
		t.Fatalf("history=%+v", history)
	}
}
