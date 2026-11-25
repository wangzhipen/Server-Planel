package settings

import (
	"context"
	"testing"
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
