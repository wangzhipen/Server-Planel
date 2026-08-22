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
