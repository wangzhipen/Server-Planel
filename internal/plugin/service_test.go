package plugin

import (
	"context"
	"errors"
	"testing"
)

func TestPluginRegistryRegistersAndTogglesWithoutExecutionHooks(t *testing.T) {
	service := NewService(nil)
	if item, err := service.Get(context.Background(), "docker"); err != nil || !item.BuiltIn || !item.Enabled {
		t.Fatalf("docker plugin=%#v err=%v", item, err)
	}
	if _, err := service.SetEnabled(context.Background(), "docker", false); !errors.Is(err, ErrProtected) {
		t.Fatalf("built-in disable=%v", err)
	}
	if err := service.Register(context.Background(), Plugin{ID: "demo", Name: "Demo", Version: "1.0", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetEnabled(context.Background(), "demo", false); err != nil {
		t.Fatal(err)
	}
	item, err := service.Get(context.Background(), "demo")
	if err != nil || item.Enabled {
		t.Fatalf("disabled plugin=%#v err=%v", item, err)
	}
	if err := service.Register(context.Background(), Plugin{ID: "demo", Name: "Demo", Version: "1.0"}); !errors.Is(err, ErrExists) {
		t.Fatalf("duplicate plugin=%v", err)
	}
}

func TestPluginRegistryRejectsUnsafeIdentifiers(t *testing.T) {
	if err := NewService(nil).Register(context.Background(), Plugin{ID: "demo/../../etc", Name: "Demo", Version: "1"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unsafe plugin id=%v", err)
	}
}

func TestPluginMarketplaceLifecycleDoesNotExecutePluginCode(t *testing.T) {
	service := NewService(nil)
	item, err := service.Install(context.Background(), Plugin{ID: "metrics", Name: "Metrics", Version: "1.0.0", Author: "Community", Dependencies: []string{"docker"}, Source: "catalog"})
	if err != nil || !item.Installed || item.BuiltIn {
		t.Fatalf("installed plugin=%#v err=%v", item, err)
	}
	upgraded, err := service.Upgrade(context.Background(), "metrics", "1.1.0")
	if err != nil || upgraded.Version != "1.1.0" {
		t.Fatalf("upgraded plugin=%#v err=%v", upgraded, err)
	}
	if err := service.Uninstall(context.Background(), "metrics"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(context.Background(), "metrics"); !errors.Is(err, ErrMissing) {
		t.Fatalf("uninstalled plugin lookup=%v", err)
	}
}

func TestPluginMarketplaceBlocksUninstallOfRequiredPlugin(t *testing.T) {
	service := NewService(nil)
	if _, err := service.Install(context.Background(), Plugin{ID: "base", Name: "Base", Version: "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Install(context.Background(), Plugin{ID: "addon", Name: "Addon", Version: "1", Dependencies: []string{"base"}}); err != nil {
		t.Fatal(err)
	}
	if err := service.Uninstall(context.Background(), "base"); !errors.Is(err, ErrRequired) {
		t.Fatalf("required uninstall=%v", err)
	}
}

func TestPluginMarketplaceRejectsUnknownDependency(t *testing.T) {
	if _, err := NewService(nil).Install(context.Background(), Plugin{ID: "addon", Name: "Addon", Version: "1", Dependencies: []string{"missing"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown dependency=%v", err)
	}
}
