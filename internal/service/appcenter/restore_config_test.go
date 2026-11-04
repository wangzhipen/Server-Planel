package appcenter

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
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

func TestRestoreConfigurationSQLFailureAndReopen(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "restore.db")
	db, err := migration.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			_ = db.Close()
		}
	}()
	repo := coreapp.NewSQLiteInstanceRepository(db.Database())
	templates := coreapp.NewOfficialTemplateRepository()
	template, err := templates.Get(ctx, "postgresql")
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.(coreapp.TemplateRegistrar).RegisterTemplate(ctx, template); err != nil {
		t.Fatal(err)
	}
	item, err := repo.Create(ctx, coreapp.AppInstance{ID: "sql-restore", HostID: "host-1", TemplateID: "postgresql", TemplateVersion: "16", Status: coreapp.InstanceStopped})
	if err != nil {
		t.Fatal(err)
	}
	if err = repo.(coreapp.ConfigurationReplacer).ReplaceConfig(ctx, item.ID, coreapp.AppConfiguration{Values: map[string]any{"database": "before", "user": "before"}, SecretKeys: []string{"password"}}); err != nil {
		t.Fatal(err)
	}
	s := NewService(templates, repo, nil, appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, nil, nil, nil)
	actor := hosts.User{ID: "admin", Role: "admin"}
	if _, err = db.Database().Exec(`CREATE TRIGGER fail_restore_field BEFORE INSERT ON app_instance_configs WHEN NEW.instance_id='sql-restore' AND NEW.key='user' AND NEW.value_json='"reject"' BEGIN SELECT RAISE(ABORT,'isolated restore failure'); END;`); err != nil {
		t.Fatal(err)
	}
	if err = s.RestoreConfiguration(ctx, actor, item.ID, map[string]any{"database": "partial", "user": "reject"}); err == nil {
		t.Fatal("expected actual SQL insertion failure")
	}
	old, err := repo.LoadConfig(ctx, item.ID)
	if err != nil || old.Values["database"] != "before" || old.Values["user"] != "before" || len(old.SecretKeys) != 1 {
		t.Fatalf("partial SQL write survived: %+v, %v", old, err)
	}
	if err = s.RestoreConfiguration(ctx, actor, item.ID, map[string]any{"database": "after", "user": "restored"}); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = migration.Open(file)
	if err != nil {
		t.Fatal(err)
	}
	repo = coreapp.NewSQLiteInstanceRepository(db.Database())
	restarted := NewService(templates, repo, nil, s.Hosts, nil, nil, nil)
	got, err := restarted.GetInstance(ctx, actor, item.ID)
	if err != nil || got.Status != coreapp.InstanceStopped || got.Configuration.Values["database"] != "after" || len(got.Configuration.SecretKeys) != 1 {
		t.Fatalf("reopen state=%+v, %v", got, err)
	}
}
