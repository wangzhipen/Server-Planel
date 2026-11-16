package k8s

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A cluster whose Agent is offline is removed even with cleanup asked for:
// there is nothing the panel can reach to clean, so it is only forgotten.
func TestRemoveForgetsAnUnreachableClusterWithCleanup(t *testing.T) {
	service, _, cluster := newTestService(t)
	service.drop(cluster.ID)
	service.DialAgent = func(context.Context, string, string, bool) (net.Conn, error) {
		return nil, errors.New("agent offline")
	}
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	if err := service.Remove(context.Background(), admin, cluster.ID, true); err != nil {
		t.Fatalf("remove = %v; an unreachable cluster must still be removed", err)
	}
	if _, _, err := service.Store.Get(context.Background(), cluster.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cluster still stored after removal: %v", err)
	}
}
