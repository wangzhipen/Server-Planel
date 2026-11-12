package backupcenter

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestMigrationPlanAndMigrateArtifact(t *testing.T) {
	root := t.TempDir()
	service := NewService(NewMemoryRepository(root), root, []string{root}, nil)
	ctx := context.Background()
	admin := hosts.User{ID: "admin", Role: "admin"}
	now := time.Now()
	save := func(id string, source Source, created time.Time) Artifact {
		item := writeArtifact(t, service, root, id, []byte("archive "+id), created)
		item.Source, item.HostID, item.Name = source, source.HostID, source.Name
		if err := service.Repository.SaveArtifact(ctx, item); err != nil {
			t.Fatal(err)
		}
		return item
	}
	site := Source{Kind: SourceFiles, HostID: "old", Name: "site", Path: "/var/www/shop"}
	save("site-1", site, now.Add(-48*time.Hour))
	newestSite := save("site-2", site, now.Add(-time.Hour))
	save("etc", Source{ID: HostConfigSourceID("old"), Kind: SourceFiles, HostID: "old", Name: "config", Path: "/etc"}, now.Add(-time.Hour))
	db := save("db", Source{Kind: SourceDatabase, HostID: "old", Name: "shop db", Engine: "mysql", Database: "shop", CredentialID: "cred-old", Port: 3306}, now.Add(-time.Hour))
	save("app", Source{Kind: SourceApplication, HostID: "old", Name: "redis", ApplicationInstanceID: "inst-1"}, now.Add(-time.Hour))
	save("other-host", Source{Kind: SourceFiles, HostID: "elsewhere", Name: "x", Path: "/srv/x"}, now)

	if _, err := service.MigrationPlanForActor(ctx, admin, "old", "old"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("same host: %v", err)
	}
	if _, err := service.MigrationPlanForActor(ctx, hosts.User{ID: "v", Role: "viewer"}, "old", "new"); err == nil {
		t.Fatal("a viewer planned a move")
	}

	// Without a host probe the move cannot start.
	plan, err := service.MigrationPlanForActor(ctx, admin, "old", "new")
	if err != nil {
		t.Fatal(err)
	}
	if plan.CanStart || len(plan.Items) != 4 {
		t.Fatalf("plan without probe %+v", plan)
	}
	steps := []string{}
	for _, item := range plan.Items {
		steps = append(steps, item.Kind+":"+item.ArtifactID)
	}
	if got := steps; got[0] != "application:app" || got[1] != "config:etc" || got[2] != "database:db" || got[3] != "files:site-2" {
		t.Fatalf("order %v", got)
	}
	if plan.Items[1].Action != "stage" || plan.Items[1].TargetPath != plan.StageDir || plan.Items[3].TargetPath != "/var/www" {
		t.Fatalf("targets %+v", plan.Items)
	}
	if plan.Items[0].Ready || plan.Items[2].Ready || !plan.Items[3].Ready {
		t.Fatalf("readiness %+v", plan.Items)
	}

	connections := map[string]string{}
	service.DatabaseConnection = func(_ context.Context, _ hosts.User, hostID, engine string) (string, int, bool) {
		id, ok := connections[hostID+"/"+engine]
		return id, 3307, ok
	}
	service.ProbeHost = func(_ context.Context, _ hosts.User, hostID string, _ bool) (HostFacts, error) {
		if hostID == "old" {
			return HostFacts{Name: "old", Family: "debian", Online: false}, nil
		}
		return HostFacts{Name: "new", Family: "rhel", Online: true, FreeBytes: 1 << 40, Tools: []string{"tar"}}, nil
	}
	plan, _ = service.MigrationPlanForActor(ctx, admin, "old", "new")
	if !plan.CanStart {
		t.Fatalf("checks %+v", plan.Checks)
	}
	warned := map[string]bool{}
	for _, check := range plan.Checks {
		if !check.OK {
			warned[check.Name] = true
		}
	}
	if !warned["same_family"] || !warned["mysql_client"] || len(warned) != 2 {
		t.Fatalf("warnings %+v", plan.Checks)
	}
	// An offline or Windows target blocks.
	service.ProbeHost = func(_ context.Context, _ hosts.User, hostID string, _ bool) (HostFacts, error) {
		return HostFacts{Online: hostID == "new", Family: "windows", Tools: []string{"tar"}}, nil
	}
	if plan, _ = service.MigrationPlanForActor(ctx, admin, "old", "new"); plan.CanStart {
		t.Fatal("windows target accepted")
	}

	// Files: a separate record sharing the archive.
	clone, err := service.MigrateArtifact(ctx, admin, newestSite.ID, "new")
	if err != nil {
		t.Fatal(err)
	}
	if clone.ID == newestSite.ID || clone.Path == newestSite.Path || clone.Source.HostID != "new" || clone.HostID != "new" || clone.PolicyID != "" || clone.Metadata[metaMigratedFrom] != newestSite.ID {
		t.Fatalf("clone %+v", clone)
	}
	if data, err := os.ReadFile(clone.Path); err != nil || string(data) != "archive site-2" {
		t.Fatalf("clone file %q %v", data, err)
	}
	again, err := service.MigrateArtifact(ctx, admin, newestSite.ID, "new")
	if err != nil || again.ID != clone.ID {
		t.Fatalf("second move made another record: %+v %v", again, err)
	}
	if _, err := service.MigrateArtifact(ctx, admin, clone.ID, "other"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moved a moved backup: %v", err)
	}
	if _, err := service.MigrateArtifact(ctx, admin, newestSite.ID, "old"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moved onto its own host: %v", err)
	}
	if _, err := service.MigrateArtifact(ctx, admin, "app", "new"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("moved an application: %v", err)
	}
	// Deleting the moved record leaves the original backup alone.
	if err := service.DeleteArtifact(ctx, admin, clone.ID, true); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(newestSite.Path); err != nil || string(data) != "archive site-2" {
		t.Fatalf("original lost: %q %v", data, err)
	}
	if _, err := service.Repository.GetArtifact(ctx, newestSite.ID); err != nil {
		t.Fatal(err)
	}

	// Databases need the new host's saved connection.
	if _, err := service.MigrateArtifact(ctx, admin, db.ID, "new"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("database without connection: %v", err)
	}
	connections["new/mysql"] = "cred-new"
	moved, err := service.MigrateArtifact(ctx, admin, db.ID, "new")
	if err != nil {
		t.Fatal(err)
	}
	if moved.Source.CredentialID != "cred-new" || moved.Source.Port != 3307 || moved.Source.Database != "shop" {
		t.Fatalf("database source %+v", moved.Source)
	}
	// The plan now points at the moved record and no longer asks for the
	// connection.
	plan, _ = service.MigrationPlanForActor(ctx, admin, "old", "new")
	for _, item := range plan.Items {
		if item.Kind == "database" && (item.Migrated == nil || item.Migrated.ID != moved.ID || len(item.Problems) != 0) {
			t.Fatalf("database item %+v", item)
		}
	}
}
