package aitools

import (
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"testing"
)

func TestScheduledTaskCatalogueIsAdminOnly(t *testing.T) {
	deps := &Deps{Hosts: &hosts.AccessResolver{}, Scheduled: &aiauto.Service{}}
	for _, role := range []string{"admin", "member", "readonly", "user"} {
		tools := deps.Toolset()(context.Background(), "fixture", role, "", "")
		found := false
		for _, tool := range tools {
			if tool.Name == "scheduled_tasks" {
				found = true
			}
		}
		if found != (role == "admin") {
			t.Fatalf("role=%s scheduled_tasks exposed=%v", role, found)
		}
	}
}
