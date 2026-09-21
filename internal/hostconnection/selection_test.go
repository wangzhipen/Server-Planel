package hostconnection

import (
	"context"
	"errors"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestSelectUsesAuthorizedConfiguredHostModeWithoutFallback(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "agent", ConnectionMode: "agent", Enabled: true},
		hosts.Host{ID: "direct", ConnectionMode: "direct", Enabled: true},
	)
	access := hosts.NewAccessResolver(repository, map[string][]string{"member": {"agent"}})
	manager := New(nil, nil, nil)
	manager.ConfigureHostAccess(access, nil)
	actor := hosts.User{ID: "member", Role: "member"}
	selected, err := manager.Select(context.Background(), actor, "agent")
	if err != nil || selected.Transport != TransportDirectAgent || selected.ConnectionMode != "agent" {
		t.Fatalf("agent selection=%+v err=%v", selected, err)
	}
	if _, err := manager.Select(context.Background(), actor, "direct"); !errors.Is(err, hosts.ErrDenied) {
		t.Fatalf("unauthorized direct selection error=%v", err)
	}
}
