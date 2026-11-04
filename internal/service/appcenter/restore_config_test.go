package appcenter

import (
	"context"
	"errors"
	"testing"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestRestoreConfigurationKeepsQuiescedApplicationStopped(t *testing.T) {
	ctx := context.Background()
	r := coreapp.NewMemoryInstanceRepository()
	vault := coreapp.NewMemorySecretVault()
	deployment := &appDeploymentStub{}
	s := NewService(coreapp.NewOfficialTemplateRepository(), r, vault, appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	item, err := r.Create(ctx, coreapp.AppInstance{ID: "restore-stopped", HostID: "host-1", TemplateID: "postgresql", TemplateVersion: "16", Status: coreapp.InstanceStopped})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SaveConfig(ctx, item.ID, "database", "before", false); err != nil {
		t.Fatal(err)
	}
	if err = r.SaveConfig(ctx, item.ID, "password", nil, true); err != nil {
		t.Fatal(err)
	}
	if err = vault.Put(ctx, item.ID, "password", "existing-secret"); err != nil {
		t.Fatal(err)
	}
	actor := hosts.User{ID: "admin", Role: "admin"}
	if err = s.RestoreConfiguration(ctx, actor, item.ID, map[string]any{"database": "restored", "user": "app"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInstance(ctx, actor, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != coreapp.InstanceStopped || got.DeploymentTaskID != "" || deployment.task.ID != "" {
		t.Fatalf("restore started a deployment: %+v", got)
	}
	if got.Configuration.Values["database"] != "restored" || len(got.Configuration.SecretKeys) != 1 {
		t.Fatalf("configuration=%+v", got.Configuration)
	}
	if secret, e := vault.Get(ctx, item.ID, "password"); e != nil || secret != "existing-secret" {
		t.Fatal("secret changed")
	}
	for _, values := range []map[string]any{{"password": "must-not-import"}, {"unknown": "x"}} {
		if err = s.RestoreConfiguration(ctx, actor, item.ID, values); !errors.Is(err, coreapp.ErrInvalidConfiguration) {
			t.Fatalf("unsafe field error=%v", err)
		}
	}
	if err = s.RestoreConfiguration(ctx, hosts.User{ID: "reader", Role: "user"}, item.ID, map[string]any{}); !errors.Is(err, coreapp.ErrPermissionDenied) {
		t.Fatalf("permission=%v", err)
	}
	if _, err = s.UpdateConfig(ctx, actor, item.ID, ConfigUpdateInput{Confirm: true}); !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("ordinary stopped edit restriction changed: %v", err)
	}
	unlock, err := s.acquireOperation(ctx, item.ID, "other-operation")
	if err != nil {
		t.Fatal(err)
	}
	err = s.RestoreConfiguration(ctx, actor, item.ID, map[string]any{"database": "conflicting"})
	unlock()
	if !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("concurrent restore=%v", err)
	}
	item.Status = coreapp.InstanceRunning
	if _, err = r.Update(ctx, item); err != nil {
		t.Fatal(err)
	}
	if err = s.RestoreConfiguration(ctx, actor, item.ID, map[string]any{"database": "running-write"}); !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("running restore=%v", err)
	}
	config, err := r.LoadConfig(ctx, item.ID)
	if err != nil || config.Values["database"] != "restored" {
		t.Fatalf("rejected operation modified config: %+v, %v", config, err)
	}
}
