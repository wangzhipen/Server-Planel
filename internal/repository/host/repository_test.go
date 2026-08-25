package host

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestAccessAdapterPreservesHostIsolation(t *testing.T) {
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "host-a", Name: "A", Address: "192.0.2.1", Enabled: true},
		hosts.Host{ID: "host-b", Name: "B", Address: "192.0.2.2", Enabled: true},
	)
	access := hosts.NewAccessResolver(repository, map[string][]string{"member-1": {"host-a"}})
	adapter := NewAccessAdapter(access)
	items, err := adapter.List(context.Background(), hosts.User{ID: "member-1", Role: "member"})
	if err != nil || len(items) != 1 || items[0].ID != "host-a" {
		t.Fatalf("items=%+v err=%v", items, err)
	}
	if _, err := adapter.Get(context.Background(), hosts.User{ID: "member-1", Role: "member"}, "host-b"); err != hosts.ErrDenied {
		t.Fatalf("denied error=%v", err)
	}
}
