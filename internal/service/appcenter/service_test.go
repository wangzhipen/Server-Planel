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
}

func TestActionRequiresConfirmation(t *testing.T) {
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{env: coredeployment.Environment{}}, appDockerStub{}, nil)
	_, _, err := service.Action(context.Background(), hosts.User{ID: "admin", Role: "admin"}, "missing", ActionInput{Action: "restart"})
	if err != coreapp.ErrConfirmation {
		t.Fatalf("err=%v", err)
	}
}
