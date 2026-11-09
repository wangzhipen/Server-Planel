package plugin

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	coremcp "github.com/dapenginfo/server-panel-v4/internal/mcp"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
)

func TestPluginReplaceKeepsEnabledUnlessItAsksForMore(t *testing.T) {
	ctx := context.Background()
	mcpRegistry := coremcp.NewRegistry(nil)
	service := NewService(pluginregistry.NewService(nil), mcpservice.NewService(mcpRegistry, nil), nil)
	admin := hosts.User{ID: "admin-1", Role: "admin"}
	tool := pluginregistry.ToolManifest{Name: "metrics.summary", Description: "Read-only summary", Permission: "host.read", ReadOnly: true}
	v1 := pluginregistry.Manifest{ID: "metrics", Name: "Metrics", Version: "1.9.0", Description: "Read-only metrics", Type: "monitoring", Permissions: []string{"host.read"}, MCPTools: []pluginregistry.ToolManifest{tool}}
	if _, err := service.Install(ctx, admin, v1); err != nil {
		t.Fatal(err)
	}
	if _, err := service.SetEnabled(ctx, admin, "metrics", true); err != nil {
		t.Fatal(err)
	}

	same := v1
	same.Version = "1.10.0"
	same.Description = "Read-only metrics, faster"
	preview, err := service.Preview(ctx, admin, same)
	if err != nil || preview.Change != "upgrade" || preview.Existing == nil || len(preview.AddedPermissions) != 0 {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	if _, err := service.Preview(ctx, hosts.User{ID: "m", Role: "member"}, same); !errors.Is(err, ErrPermissionDenied) {
		t.Fatalf("member preview err=%v", err)
	}
	item, held, err := service.Replace(ctx, admin, same)
	if err != nil || held || !item.Enabled || item.Version != "1.10.0" || len(mcpRegistry.Tools(ctx)) != 1 {
		t.Fatalf("same-permission upgrade item=%+v held=%v err=%v", item, held, err)
	}

	more := same
	more.Version = "2.0.0"
	more.Permissions = []string{"host.read", "host.metrics"}
	preview, _ = service.Preview(ctx, admin, more)
	if len(preview.AddedPermissions) != 1 || preview.AddedPermissions[0] != "host.metrics" {
		t.Fatalf("added permissions=%v", preview.AddedPermissions)
	}
	item, held, err = service.Replace(ctx, admin, more)
	if err != nil || !held || item.Enabled || len(mcpRegistry.Tools(ctx)) != 0 {
		t.Fatalf("wider upgrade item=%+v held=%v err=%v", item, held, err)
	}

	older := more
	older.Version = "1.0.0"
	if preview, _ := service.Preview(ctx, admin, older); preview.Change != "downgrade" {
		t.Fatalf("downgrade change=%s", preview.Change)
	}

	builtIn := pluginregistry.Manifest{ID: "deployment", Name: "Deploy", Version: "9.0.0", Description: "x", Type: "deployment"}
	if _, _, err := service.Replace(ctx, admin, builtIn); !errors.Is(err, ErrBuiltIn) {
		t.Fatalf("replace built-in err=%v", err)
	}
	if got, err := service.Get(ctx, "deployment"); err != nil || !got.BuiltIn {
		t.Fatalf("built-in after refusal=%+v err=%v", got, err)
	}
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.10.0", "1.9.2", 1}, {"v2", "1.99", 1}, {"1.0", "1.0.0", 0}, {"1.0", "1.0.1", -1},
		{"1.0", "1.0-beta", 1}, {"1.0-beta", "1.0-alpha", 1}, {"1.2.3", "1.2.3", 0},
	}
	for _, c := range cases {
		if got := compareVersions(c.a, c.b); got != c.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}
