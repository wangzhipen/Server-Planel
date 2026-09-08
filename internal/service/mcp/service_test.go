package mcp

import (
	"context"
	"errors"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type fakeRegistry struct{}

func (fakeRegistry) List(context.Context) []core.ConnectorView { return []core.ConnectorView{} }
func (fakeRegistry) Tools(context.Context) []core.ToolDefinition {
	return []core.ToolDefinition{{Name: "linux.host.info"}}
}
func (fakeRegistry) ContractHash() string { return "contract-hash" }
func (fakeRegistry) Install(context.Context, core.Manifest) (core.ConnectorView, error) {
	return core.ConnectorView{}, nil
}
func (fakeRegistry) Remove(context.Context, string) error { return nil }
func (fakeRegistry) SetEnabled(context.Context, string, bool) (core.ConnectorView, error) {
	return core.ConnectorView{}, nil
}
func (fakeRegistry) Update(context.Context, string, string) (core.ConnectorView, error) {
	return core.ConnectorView{}, nil
}

type fakeGateway struct{}

func (fakeGateway) Invoke(context.Context, core.User, string, string, map[string]any) (any, error) {
	return map[string]any{"ok": true}, nil
}

func TestServiceUsesRegistryAndGatewaySeams(t *testing.T) {
	service := NewService(fakeRegistry{}, fakeGateway{})
	hash, tools, err := service.Tools(context.Background())
	if err != nil || hash != "contract-hash" || len(tools) != 1 {
		t.Fatalf("unexpected tools result: %q %#v %v", hash, tools, err)
	}
	result, err := service.Invoke(context.Background(), core.User{ID: "u1"}, "host-1", "linux.host.info", nil)
	if err != nil || result.(map[string]any)["ok"] != true {
		t.Fatalf("unexpected invoke result: %#v %v", result, err)
	}
	if _, err := service.Install(context.Background(), core.User{ID: "member", Role: "member"}, core.Manifest{ID: "blocked"}); !errors.Is(err, core.ErrDenied) {
		t.Fatalf("member install error=%v, want denial", err)
	}
}
