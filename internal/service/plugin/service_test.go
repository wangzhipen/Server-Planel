package plugin

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	coremcp "github.com/dapenginfo/server-panel-v4/internal/mcp"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
)

type auditRecorder struct{ events []audit.Event }

func (r *auditRecorder) Record(_ context.Context, event audit.Event) error {
	r.events = append(r.events, event)
	return nil
}

func TestPluginServiceProtectsLifecycleAndRegistersReadOnlyMCPMetadata(t *testing.T) {
	recorder := &auditRecorder{}
	registry := pluginregistry.NewService(nil)
	mcpRegistry := coremcp.NewRegistry(nil)
	service := NewService(registry, mcpservice.NewService(mcpRegistry, nil), recorder)
	manifest := pluginregistry.Manifest{
		Name: "Metrics", Version: "1.0.0", Description: "Read-only metrics", Type: "monitoring", Frontend: true,
		Permissions: []string{"host.read"}, MCPTools: []pluginregistry.ToolManifest{{Name: "metrics.summary", Description: "Read-only summary", Permission: "host.read", ReadOnly: true}},
	}
	member := hosts.User{ID: "member-1", Role: "member"}
	if _, err := service.Install(context.Background(), member, manifest); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("member install=%v", err)
	}
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	item, err := service.Install(context.Background(), admin, manifest)
	if err != nil || item.Status != "installed" {
		t.Fatalf("install item=%#v err=%v", item, err)
	}
	if len(mcpRegistry.Tools(context.Background())) != 0 {
		t.Fatalf("MCP tools=%#v", mcpRegistry.Tools(context.Background()))
	}
	if _, err := service.SetEnabled(context.Background(), admin, item.ID, true); err != nil {
		t.Fatal(err)
	}
	if len(mcpRegistry.Tools(context.Background())) != 1 {
		t.Fatal("enabled plugin tools unavailable")
	}
	if item, err = service.Get(context.Background(), item.ID); err != nil || item.Status != "enabled" {
		t.Fatalf("enabled item=%#v err=%v", item, err)
	}
	if err := service.Uninstall(context.Background(), admin, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Get(context.Background(), item.ID); !errors.Is(err, pluginregistry.ErrMissing) {
		t.Fatalf("uninstalled item=%v", err)
	}
	for _, event := range recorder.events {
		if event.Action == "plugin.install" || event.Action == "plugin.enable" || event.Action == "plugin.uninstall" {
			if event.UserID == "" || event.Target == "" {
				t.Fatalf("incomplete audit=%#v", event)
			}
		}
	}
}
