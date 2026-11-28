package web

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/contract"
)

// What a read-only account may still write, and all an auditor may call.
// A route added anywhere else must be refused for both.
var (
	readOnlyWrites = []string{"/api/v8/account", "/api/v8/ai/chat", "/api/v8/ai/conversations", "/api/v8/ai/diagnostics", "/api/v8/ai/memory", "/api/v8/notifications/read", "/api/v8/notifications/read-all", "/api/v8/notifications/unread", "/api/v8/blueprints/{blueprintId}/plan", "/api/v8/hosts/{hostId}/redis", "/api/v8/hosts/{hostId}/database/data/tables", "/api/v8/hosts/{hostId}/database/data/columns", "/api/v8/hosts/{hostId}/database/data/query", "/api/v8/session"}
	auditorRoutes  = []string{"/api/v8/account", "/api/v8/session", "/api/v8/features", "/api/v8/audit", "/api/v8/log-audit", "/api/v8/log-search", "/api/v8/terminal/recordings", "/api/v8/terminal/recording-settings", "/api/v8/desktop/recordings", "/api/v8/desktop/recording-settings", "/api/v8/notifications", "/api/v8/runtime", "/api/v8/hosts/{hostId}/log-audit", "/api/v8/hosts/{hostId}/log-sources"}
)

func under(path string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func roleMatrixServer() *Server {
	store := auth.NewMemoryStore()
	for _, role := range []string{"admin", "member", "user", "readonly", "auditor"} {
		store.AddUser(auth.User{ID: role + "-1", Username: role, Role: role, Password: "x", Enabled: true})
	}
	services := NewTestServices()
	services.Auth = auth.NewService(store, time.Hour)
	return NewServer(services)
}

func matrixPath(path string) string {
	out := []string{}
	for _, part := range strings.Split(path, "/") {
		if strings.HasPrefix(part, "{") {
			part = "x1"
			if len(out) > 0 && out[len(out)-1] == "hosts" {
				part = "host-1"
			}
		}
		out = append(out, part)
	}
	return strings.Join(out, "/")
}

// Every route of the contract, as each role: what the gateway must refuse is
// refused before any handler decides.
func TestRoleMatrixOfEveryContractRoute(t *testing.T) {
	server := roleMatrixServer()
	ctx := context.Background()
	call := func(role, method, path string) int {
		status, _, err := server.CallAPIAs(ctx, role+"-1", method, path, nil, []byte(`{}`))
		if err != nil {
			return 0
		}
		return status
	}
	checked := 0
	for _, route := range contract.Routes() {
		if !strings.HasPrefix(route.Path, "/api/v8/") || route.Permission == "public" {
			continue
		}
		path := matrixPath(route.Path)
		write := route.Method != http.MethodGet
		if write && !under(route.Path, readOnlyWrites) {
			if got := call("readonly", route.Method, path); got != http.StatusForbidden {
				t.Errorf("readonly %s %s (%s) = %d", route.Method, route.Path, route.Name, got)
			}
		}
		if route.Permission == "admin" && !under(route.Path, auditorRoutes) {
			for _, role := range []string{"member", "user"} {
				if got := call(role, route.Method, path); got != http.StatusForbidden {
					t.Errorf("%s on an admin route %s %s (%s) = %d", role, route.Method, route.Path, route.Name, got)
				}
			}
		}
		if under(route.Path, auditorRoutes) || (route.Path == "/api/v8/hosts" && !write) {
			// Reading is what an auditor is for.
		} else if got := call("auditor", route.Method, path); got != http.StatusForbidden {
			t.Errorf("auditor %s %s (%s) = %d", route.Method, route.Path, route.Name, got)
		}
		// The two audit-log reads answer 404 for a host the caller cannot see,
		// in their handlers; everything else is refused at the gateway.
		if strings.HasPrefix(route.Path, "/api/v8/hosts/{hostId}") && route.Name != "v8.logaudit.host.summary" && route.Name != "v8.logsearch.host.sources" {
			if got := call("member", route.Method, path); got != http.StatusForbidden {
				t.Errorf("member without a grant %s %s (%s) = %d", route.Method, route.Path, route.Name, got)
			}
		}
		checked++
	}
	if checked < 300 {
		t.Fatalf("only %d routes checked", checked)
	}
}
