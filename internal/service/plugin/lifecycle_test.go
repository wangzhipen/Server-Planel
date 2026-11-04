package plugin

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
	registry "github.com/dapenginfo/server-panel-v4/internal/plugin"
	mcpservice "github.com/dapenginfo/server-panel-v4/internal/service/mcp"
	"testing"
	"time"
)

type failingMCP struct {
	*mcpservice.Service
	fail bool
}

func (m *failingMCP) SetEnabled(ctx context.Context, u core.User, id string, on bool) (core.ConnectorView, error) {
	item, err := m.Service.SetEnabled(ctx, u, id, on)
	if m.fail {
		m.fail = false
		return item, errors.New("injected persistence acknowledgement failure")
	}
	return item, err
}
func TestPluginLifecycleCompensatesAndRecoversInterruptedOperation(t *testing.T) {
	ctx := context.Background()
	r := registry.NewService(nil)
	mc := core.NewRegistry(nil)
	m := &failingMCP{Service: mcpservice.NewService(mc, nil)}
	s := NewService(r, m, nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	item, err := s.Install(ctx, admin, registry.Manifest{ID: "lifecycle", Name: "Lifecycle", Type: "monitoring", Version: "1.0.0", MCPTools: []registry.ToolManifest{{Name: "lifecycle.read", Description: "Read summary", Permission: "host.read", ReadOnly: true}}})
	if err != nil {
		t.Fatal(err)
	}
	item, err = s.SetEnabled(ctx, admin, item.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	m.fail = true
	if _, err := s.SetEnabled(ctx, admin, item.ID, false); err == nil {
		t.Fatal("injected failure was ignored")
	}
	got, err := s.Get(ctx, item.ID)
	if err != nil || !got.Enabled || len(mc.Tools(ctx)) != 1 {
		t.Fatalf("rollback diverged: %+v %v", got, err)
	}
	_, connectors, _, _ := m.Contract(ctx)
	var before *core.ConnectorView
	for _, c := range connectors {
		if c.Manifest.ID == item.ID {
			copy := c
			before = &copy
		}
	}
	j := registry.LifecycleJournal{MCPBefore: before, Snapshot: true, Owner: "crashed", UserID: admin.ID, PluginID: item.ID, Previous: &item, MCPExisted: true, Expires: time.Now().Add(-time.Minute)}
	if err := r.BeginLifecycle(ctx, j); err != nil {
		t.Fatal(err)
	}
	_, _ = r.SetEnabled(ctx, item.ID, false)
	_, _ = m.SetEnabled(ctx, core.User{ID: admin.ID, Role: "admin"}, item.ID, false)
	restarted := NewService(r, m, nil)
	got, err = restarted.Get(ctx, item.ID)
	if err != nil || !got.Enabled || len(mc.Tools(ctx)) != 1 {
		t.Fatalf("restart diverged: %+v %v", got, err)
	}
	if j, err := r.Lifecycle(ctx); err != nil || j != nil {
		t.Fatal("journal was not cleared", j, err)
	}
}
func TestDependentPluginPreventsMCPRemoval(t *testing.T) {
	ctx := context.Background()
	r := registry.NewService(nil)
	mc := core.NewRegistry(nil)
	s := NewService(r, mcpservice.NewService(mc, nil), nil)
	admin := hosts.User{ID: "admin", Role: "admin"}
	item, err := s.Install(ctx, admin, registry.Manifest{ID: "required", Name: "Required", Type: "monitoring", Version: "1", MCPTools: []registry.ToolManifest{{Name: "required.read", Description: "Read", ReadOnly: true, Permission: "host.read"}}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SetEnabled(ctx, admin, item.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Register(ctx, registry.Plugin{ID: "dependent", Name: "Dependent", Version: "1", Dependencies: []string{item.ID}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Uninstall(ctx, admin, item.ID); !errors.Is(err, registry.ErrRequired) {
		t.Fatal(err)
	}
	if len(mc.Tools(ctx)) != 1 {
		t.Fatal("dependency failure removed MCP connector")
	}
}
