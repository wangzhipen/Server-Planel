package settings

import (
	"context"
	"database/sql"
	"testing"

	_ "modernc.org/sqlite"
)

func TestModulesAreOffUntilSavedAndKept(t *testing.T) {
	ctx := context.Background()
	store := &memoryStore{values: map[string]string{}}
	service := NewService(store)
	value, err := service.Modules(ctx)
	if err != nil || value != (Modules{}) {
		t.Fatalf("default modules=%+v err=%v, want all off", value, err)
	}
	if _, err := service.SaveModules(ctx, Modules{VMLab: true, Plugins: true}); err != nil {
		t.Fatal(err)
	}
	loaded, err := NewService(store).Modules(ctx)
	if err != nil || loaded != (Modules{VMLab: true, Plugins: true}) {
		t.Fatalf("saved modules=%+v err=%v", loaded, err)
	}
	if _, err := service.SaveModules(ctx, Modules{}); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := service.Modules(ctx); loaded != (Modules{}) {
		t.Fatalf("turned off modules=%+v", loaded)
	}
}

func TestModulesTravelWithSettingsExport(t *testing.T) {
	ctx := context.Background()
	source := NewService(&memoryStore{values: map[string]string{}})
	if _, err := source.SaveModules(ctx, Modules{K8s: true}); err != nil {
		t.Fatal(err)
	}
	document, err := source.ExportAll(ctx, "test")
	if err != nil || document.Modules == nil || !document.Modules.K8s {
		t.Fatalf("export modules=%+v err=%v", document.Modules, err)
	}
	target := NewService(&memoryStore{values: map[string]string{}})
	applied, err := target.ImportAll(ctx, document, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if loaded, _ := target.Modules(ctx); loaded != (Modules{K8s: true}) {
		t.Fatalf("imported modules=%+v applied=%v", loaded, applied)
	}
	// An older export without the section leaves the switches as they are.
	document.Modules = nil
	if _, err := target.ImportAll(ctx, document, false, false); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := target.Modules(ctx); loaded != (Modules{K8s: true}) {
		t.Fatalf("modules after an import without them=%+v", loaded)
	}
}

func TestModulesSeedFromWhatThePanelAlreadyUses(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, statement := range []string{
		"CREATE TABLE k8s_clusters (id TEXT)",
		"INSERT INTO k8s_clusters VALUES ('c1')",
		"CREATE TABLE plugins (id TEXT, built_in BOOLEAN)",
		"INSERT INTO plugins VALUES ('builtin', 1)",
		// no vmlab_instances table: that module never started
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	store := &memoryStore{values: map[string]string{}}
	service := NewService(store)
	value, seeded, err := service.SeedModulesFromUse(ctx, db)
	if err != nil || !seeded || value != (Modules{K8s: true}) {
		t.Fatalf("seeded=%t modules=%+v err=%v, want only k8s on", seeded, value, err)
	}
	if _, err := db.Exec("INSERT INTO plugins VALUES ('mine', 0)"); err != nil {
		t.Fatal(err)
	}
	// Seeding happens once; an administrator's later choice is kept.
	if _, err := service.SaveModules(ctx, Modules{}); err != nil {
		t.Fatal(err)
	}
	value, seeded, err = service.SeedModulesFromUse(ctx, db)
	if err != nil || seeded || value != (Modules{}) {
		t.Fatalf("second seed: seeded=%t modules=%+v err=%v", seeded, value, err)
	}
	fresh := NewService(&memoryStore{values: map[string]string{}})
	if value, _, _ := fresh.SeedModulesFromUse(ctx, db); value != (Modules{K8s: true, Plugins: true}) {
		t.Fatalf("installed plugin: modules=%+v", value)
	}
}

func TestLaterSwitchesSettleFromUseOnce(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("CREATE TABLE audit_archive (segment_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO audit_archive VALUES ('s1')"); err != nil {
		t.Fatal(err)
	}
	// Switches saved before sso and auditKeep existed, and SSO turned on.
	store := &memoryStore{values: map[string]string{
		modulesKey: `{"k8s":true,"vmlab":false,"mcp":false,"plugins":false}`,
		"auth.sso": `{"oidc":{"enabled":true},"ldap":{"enabled":false}}`,
	}}
	service := NewService(store)
	value, seeded, err := service.SeedModulesFromUse(ctx, db)
	if err != nil || !seeded || value != (Modules{K8s: true, SSO: true, AuditKeep: true}) {
		t.Fatalf("value=%+v seeded=%v err=%v", value, seeded, err)
	}
	// Once saved with them, an administrator's choice stands.
	if _, err := service.SaveModules(ctx, Modules{K8s: true}); err != nil {
		t.Fatal(err)
	}
	value, seeded, err = service.SeedModulesFromUse(ctx, db)
	if err != nil || seeded || value != (Modules{K8s: true}) {
		t.Fatalf("second start value=%+v seeded=%v err=%v", value, seeded, err)
	}
	// A fresh panel with nothing in use: all off.
	fresh := NewService(&memoryStore{values: map[string]string{}})
	value, _, err = fresh.SeedModulesFromUse(ctx, nil)
	if err != nil || value != (Modules{}) {
		t.Fatalf("fresh value=%+v err=%v", value, err)
	}
}
