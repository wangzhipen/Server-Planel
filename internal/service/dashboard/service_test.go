package dashboard

import (
	"context"
	"testing"

	legacydashboard "github.com/dapenginfo/server-panel-v4/internal/dashboard"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestOperationsKeepsDashboardAggregationBehindV8Service(t *testing.T) {
	repository := hosts.NewMemoryRepository(hosts.Host{ID: "host-1", Enabled: true})
	service := NewService(&legacydashboard.Service{Hosts: hosts.NewAccessResolver(repository, nil)})
	snapshot, err := service.Operations(context.Background(), hosts.User{ID: "admin", Role: "admin"})
	if err != nil || snapshot.Hosts.Total != 1 || !snapshot.Health.AISuggestion.ReadOnly {
		t.Fatalf("snapshot=%#v err=%v", snapshot, err)
	}
}
