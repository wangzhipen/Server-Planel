package appcenter

import (
	"context"
	"errors"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"testing"
)

type failedConfigApplier struct{}

func (failedConfigApplier) FailedConfigurationApplyIsAtomic() bool { return true }

func (failedConfigApplier) ApplyConfiguration(context.Context, hosts.User, coreapp.AppInstance, map[string]any, map[string]string) (coredeployment.Task, error) {
	return coredeployment.Task{}, errors.New("isolated apply failure")
}
func TestFailedConfigApplyRestoresOriginalPublicConfig(t *testing.T) {
	ctx := context.Background()
	r := coreapp.NewMemoryInstanceRepository()
	s := NewService(coreapp.NewOfficialTemplateRepository(), r, coreapp.NewMemorySecretVault(), appHostAccess{host: hosts.Host{ID: "host-1", Enabled: true}}, &appDeploymentStub{}, appDockerStub{}, nil)
	s.Applier = failedConfigApplier{}
	item, err := r.Create(ctx, coreapp.AppInstance{ID: "app-review", TemplateID: "postgresql", TemplateVersion: "16", HostID: "host-1", Status: coreapp.InstanceRunning})
	if err != nil {
		t.Fatal(err)
	}
	if err = r.SaveConfig(ctx, item.ID, "database", "original", false); err != nil {
		t.Fatal(err)
	}
	_, err = s.UpdateConfig(ctx, hosts.User{ID: "admin", Role: "admin"}, item.ID, ConfigUpdateInput{Values: map[string]any{"database": "replacement"}, Confirm: true})
	if err == nil {
		t.Fatal("expected apply failure")
	}
	c, e := r.LoadConfig(ctx, item.ID)
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("observation: apply error=%v stored database=%v", err, c.Values["database"])
	if c.Values["database"] != "original" {
		t.Fatalf("rollback failed: %+v", c)
	}
}
