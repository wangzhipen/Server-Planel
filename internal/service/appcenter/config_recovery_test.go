package appcenter

import (
	"context"
	"errors"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"testing"
)

func TestPreparedConfigurationRecoversAfterServiceReconstruction(t *testing.T) {
	ctx := context.Background()
	r := coreapp.NewMemoryInstanceRepository()
	v := coreapp.NewMemorySecretVault()
	item, err := r.Create(ctx, coreapp.AppInstance{ID: "recover-app", HostID: "host-1", TemplateID: "postgresql", TemplateVersion: "16", Status: coreapp.InstanceRunning})
	if err != nil {
		t.Fatal(err)
	}
	old := coreapp.AppConfiguration{Values: map[string]any{"database": "original"}, SecretKeys: []string{"password"}}
	if err := r.(coreapp.ConfigurationReplacer).ReplaceConfig(ctx, item.ID, old); err != nil {
		t.Fatal(err)
	}
	if err := v.Put(ctx, item.ID, "password", "old password"); err != nil {
		t.Fatal(err)
	}
	s := NewService(coreapp.NewOfficialTemplateRepository(), r, v, appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{}, appDockerStub{}, nil)
	j := &configRecovery{ID: "operation-1", UserID: "admin", Phase: "prepared", Previous: item, PreviousConfig: old, PreviousSecrets: map[string]string{"password": "old password"}, ChangedSecrets: []string{"password", "new-secret"}}
	if err := s.saveConfigRecovery(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveConfig(ctx, item.ID, "database", "partially written", false); err != nil {
		t.Fatal(err)
	}
	if err := v.Put(ctx, item.ID, "password", "new password"); err != nil {
		t.Fatal(err)
	}
	if err := v.Put(ctx, item.ID, "new-secret", "new value"); err != nil {
		t.Fatal(err)
	}
	// Reconstruction discards every closure/local snapshot from the writer.
	restarted := NewService(s.Templates, r, v, s.Hosts, s.Deployment, s.Docker, nil)
	if _, err := restarted.GetInstance(ctx, hosts.User{ID: "admin", Role: "admin"}, item.ID); err != nil {
		t.Fatal(err)
	}
	config, err := r.LoadConfig(ctx, item.ID)
	if err != nil || config.Values["database"] != "original" {
		t.Fatal("public configuration not restored")
	}
	password, err := v.Get(ctx, item.ID, "password")
	if err != nil || password != "old password" {
		t.Fatal("secret not restored")
	}
	if _, err := v.Get(ctx, item.ID, "new-secret"); !errors.Is(err, coreapp.ErrInstanceNotFound) {
		t.Fatal("new secret survived compensation")
	}
	if pending, err := restarted.loadConfigRecovery(ctx, item.ID); err != nil || pending != nil {
		t.Fatal("completed journal retained")
	}
}

func TestUnknownApplyKeepsJournalAndBlocksNewWrites(t *testing.T) {
	ctx := context.Background()
	r := coreapp.NewMemoryInstanceRepository()
	v := coreapp.NewMemorySecretVault()
	item, err := r.Create(ctx, coreapp.AppInstance{ID: "unknown-app", HostID: "host-1", TemplateID: "postgresql", TemplateVersion: "16", Status: coreapp.InstanceRunning})
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(coreapp.NewOfficialTemplateRepository(), r, v, appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{}, appDockerStub{}, nil)
	if err := s.saveConfigRecovery(ctx, &configRecovery{ID: "unknown", UserID: "admin", Phase: "external_apply", Previous: item}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.acquireOperation(ctx, item.ID, "update_config"); !errors.Is(err, coreapp.ErrConflict) {
		t.Fatalf("new write=%v", err)
	}
	view, err := s.GetInstance(ctx, hosts.User{ID: "admin", Role: "admin"}, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != coreapp.InstanceDegraded {
		t.Fatal("unknown external result looks successful")
	}
	if pending, err := s.loadConfigRecovery(ctx, item.ID); err != nil || pending == nil {
		t.Fatal("unknown journal lost")
	}
	keys, err := v.Keys(ctx, item.ID)
	if err != nil || len(keys) != 0 {
		t.Fatal("internal journal exposed as application secret")
	}
}

func TestAsyncFailureWithoutExternalStepsRestoresOldConfig(t *testing.T) {
	ctx := context.Background()
	r := coreapp.NewMemoryInstanceRepository()
	v := coreapp.NewMemorySecretVault()
	item, err := r.Create(ctx, coreapp.AppInstance{ID: "failed-app", HostID: "host-1", TemplateID: "postgresql", TemplateVersion: "16", Status: coreapp.InstanceUpdating, DeploymentTaskID: "failed-task"})
	if err != nil {
		t.Fatal(err)
	}
	previous := item
	previous.Status = coreapp.InstanceRunning
	previous.DeploymentTaskID = "old-task"
	old := coreapp.AppConfiguration{Values: map[string]any{"database": "original"}}
	if err := r.SaveConfig(ctx, item.ID, "database", "new", false); err != nil {
		t.Fatal(err)
	}
	deployment := &appDeploymentStub{task: coredeployment.Task{ID: "failed-task", Status: coredeployment.Failed}}
	s := NewService(coreapp.NewOfficialTemplateRepository(), r, v, appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	if err := s.saveConfigRecovery(ctx, &configRecovery{ID: "async", UserID: "admin", Phase: "running", TaskID: "failed-task", Previous: previous, PreviousConfig: old}); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInstance(ctx, hosts.User{ID: "admin", Role: "admin"}, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Configuration.Values["database"] != "original" || got.DeploymentTaskID != "old-task" {
		t.Fatal("async failure did not restore old instance")
	}
}

func TestRecoveryTaskPendingAfterRestartStartsInsteadOfCancelling(t *testing.T) {
	ctx := context.Background()
	r := coreapp.NewMemoryInstanceRepository()
	v := coreapp.NewMemorySecretVault()
	item, err := r.Create(ctx, coreapp.AppInstance{ID: "restore-app", HostID: "host-1", TemplateID: "postgresql", TemplateVersion: "16", Status: coreapp.InstanceRunning})
	if err != nil {
		t.Fatal(err)
	}
	old := coreapp.AppConfiguration{Values: map[string]any{"database": "original"}}
	if err := r.(coreapp.ConfigurationReplacer).ReplaceConfig(ctx, item.ID, old); err != nil {
		t.Fatal(err)
	}
	deployment := &appDeploymentStub{task: coredeployment.Task{ID: "restore-task", Status: coredeployment.Pending}}
	s := NewService(coreapp.NewOfficialTemplateRepository(), r, v, appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, deployment, appDockerStub{}, nil)
	j := &configRecovery{ID: "recovery", UserID: "admin", Phase: "restoring", TaskID: "restore-task", Previous: item, PreviousConfig: old}
	if err := s.saveConfigRecovery(ctx, j); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetInstance(ctx, hosts.User{ID: "admin", Role: "admin"}, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if deployment.task.Status != coredeployment.Checking || got.DeploymentTaskID != "restore-task" || got.Status != coreapp.InstanceUpdating {
		t.Fatal("recovery task was not resumed")
	}
}
