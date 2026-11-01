package appcenter

import (
	"context"
	"errors"
	"testing"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestWorkingApplicationHasNothingToRollBackOrUpgrade(t *testing.T) {
	deployment := &appDeploymentStub{env: coredeployment.Environment{DockerInstalled: true, DockerRunning: true, ComposeAvailable: true, ComposeCommand: "docker compose", DiskBytes: 8 << 30, MemoryBytes: 2 << 30, DirectConnection: true, OnlineKnown: true, Online: true}}
	repository := coreapp.NewMemoryInstanceRepository()
	host := hosts.Host{ID: "direct-host", Enabled: true, ConnectionMode: "direct"}
	service := NewService(coreapp.NewOfficialTemplateRepository(), repository, coreapp.NewMemorySecretVault(), appHostAccess{host: host}, deployment, appDockerStub{}, nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	ctx := context.Background()
	instance, _, err := service.Install(ctx, admin, InstallInput{TemplateID: "nginx", HostID: host.ID, InstanceID: "rollback-target", Confirm: true})
	if err != nil {
		t.Fatal(err)
	}
	instance.Status = coreapp.InstanceRunning
	if instance, err = repository.Update(ctx, instance); err != nil {
		t.Fatal(err)
	}
	if _, _, err = service.Rollback(ctx, admin, instance.ID, true); !errors.Is(err, coreapp.ErrNoRollbackTarget) {
		t.Fatalf("rollback err = %v", err)
	}
	if _, _, err = service.Upgrade(ctx, admin, instance.ID, true); !errors.Is(err, coreapp.ErrNoNewerVersion) {
		t.Fatalf("upgrade err = %v", err)
	}
	stored, err := repository.Get(ctx, instance.ID)
	if err != nil || stored.Status == coreapp.InstanceFailed || stored.Status == coreapp.InstanceRollingBack {
		t.Fatalf("a refused rollback must leave the application alone: %+v err=%v", stored.Status, err)
	}
}

func TestCatalogDeploymentIsNotAManagedProject(t *testing.T) {
	service := NewService(coreapp.NewOfficialTemplateRepository(), coreapp.NewMemoryInstanceRepository(), coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "h", Enabled: true, ConnectionMode: "agent"}}, &appDeploymentStub{}, appDockerStub{}, nil)
	manifest, ok := coredeployment.Find("compose-demo-agent")
	if !ok {
		t.Fatal("catalog manifest is missing")
	}
	_, enabled, err := service.ManagedComposeProject(context.Background(), hosts.User{ID: "admin", Role: "admin"}, hosts.Host{ID: "h", ConnectionMode: "agent"}, manifest, "task-without-instance")
	if err != nil || enabled {
		t.Fatalf("enabled=%v err=%v", enabled, err)
	}
}
