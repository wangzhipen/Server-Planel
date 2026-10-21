package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
)

func TestCallAPIAsActsAsTheUserThroughTheGateway(t *testing.T) {
	services := NewTestServices()
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "viewer-1", Username: "viewer", Role: auth.RoleReadOnly, Password: "viewer-password", Enabled: true})
	store.AddUser(auth.User{ID: "gone-1", Username: "gone", Role: "admin", Password: "x", Enabled: false})
	services.Auth = auth.NewService(store, 0)
	server := NewServer(services)
	ctx := context.Background()

	status, body, err := server.CallAPIAs(ctx, "admin-1", http.MethodGet, "/api/v8/hosts", nil, nil)
	if err != nil || status != http.StatusOK || !strings.Contains(string(body), "host-1") {
		t.Fatalf("admin read: status=%d err=%v body=%s", status, err, body)
	}

	// A read-only account stays read-only when the AI acts for it.
	status, body, err = server.CallAPIAs(ctx, "viewer-1", http.MethodPost, "/api/v8/hosts", nil, []byte(`{"name":"x","address":"10.0.0.9"}`))
	if err != nil || status != http.StatusForbidden {
		t.Fatalf("read-only write: status=%d err=%v body=%s", status, err, body)
	}

	// A disabled account loses the AI's access at once.
	if _, _, err = server.CallAPIAs(ctx, "gone-1", http.MethodGet, "/api/v8/hosts", nil, nil); err == nil {
		t.Fatal("disabled user was allowed")
	}
	if _, _, err = server.CallAPIAs(ctx, "admin-1", http.MethodGet, "/agent/v8/register", nil, nil); err == nil {
		t.Fatal("a non-API path was allowed")
	}

	// A read-only MCP token reads clusters as a read-only user: routes
	// reserved for administrators are refused even to an administrator.
	scoped := ai.WithK8sScope(ctx, ai.K8sScope{ReadOnly: true})
	if status, body, _ = server.CallAPIAs(scoped, "admin-1", http.MethodGet, "/api/v8/k8s/backups", nil, nil); status != http.StatusForbidden {
		t.Fatalf("read-only scope on an admin K8s route: status=%d body=%s", status, body)
	}
	if status, body, _ = server.CallAPIAs(scoped, "admin-1", http.MethodGet, "/api/v8/hosts", nil, nil); status != http.StatusOK {
		t.Fatalf("other modules keep the user's role: status=%d body=%s", status, body)
	}

	// Nothing a remote client sends can take the AI's path: without a
	// session the gateway still refuses.
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/hosts", nil)
	request.Header.Set("X-Principal", "admin-1")
	server.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request status=%d", recorder.Code)
	}
}
