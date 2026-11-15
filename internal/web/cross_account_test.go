package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A member granted one host must not reach another member's host through
// any host-scoped entry, and an operate grant must not open the raw Agent
// socket that the terminal needs manage for.
func TestCrossAccountHostEntriesAreRefused(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "member-a", Username: "member-a", Role: "member", Password: "member-password", Enabled: true})
	store.AddUser(auth.User{ID: "member-b", Username: "member-b", Role: "member", Password: "member-password", Enabled: true})
	repository := hosts.NewMemoryRepository(
		hosts.Host{ID: "host-a", Name: "A", Address: "192.0.2.10", Enabled: true},
		hosts.Host{ID: "host-b", Name: "B", Address: "192.0.2.11", Enabled: true},
	)
	upgraded := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) })
	services := Services{
		Auth:        auth.NewService(store, time.Hour),
		Hosts:       hosts.NewAccessResolver(repository, map[string][]string{"member-a": {"host-a"}, "member-b": {"host-b"}}),
		HostManager: hosts.NewService(repository),
		Terminal:    upgraded,
		DirectFiles: upgraded,
		StaticDir:   filepath.Join("web", "static"),
	}
	server := NewServer(services)
	session, _, err := services.Auth.Login(context.Background(), "member-a", "member-password")
	if err != nil {
		t.Fatal(err)
	}
	send := func(method, path string) int {
		record := httptest.NewRecorder()
		request := httptest.NewRequest(method, path, nil)
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: session.Token})
		if path[:4] == "/ws/" {
			request.Header.Set("Upgrade", "websocket")
		}
		server.ServeHTTP(record, request)
		return record.Code
	}
	for _, item := range []struct{ method, path string }{
		{http.MethodGet, "/api/v8/hosts/host-b"},
		{http.MethodGet, "/api/v8/hosts/host-b/files/download?path=/etc/hostname"},
		{http.MethodPost, "/api/v8/hosts/host-b/files/archive"},
		{http.MethodGet, "/api/v8/hosts/host-b/monitor/current"},
		{http.MethodDelete, "/api/v8/hosts/host-b"},
		{http.MethodGet, "/ws/v8/terminal?hostId=host-b"},
		{http.MethodGet, "/ws/v8/files?hostId=host-b"},
		// Own host, but the terminal needs manage and a member grant made
		// without a level is operate.
		{http.MethodGet, "/ws/v8/terminal?hostId=host-a"},
	} {
		if code := send(item.method, item.path); code != http.StatusForbidden {
			t.Errorf("%s %s status=%d, want 403", item.method, item.path, code)
		}
	}
	// The raw Agent socket is only reached through the desktop gateway, so
	// outside it the path is unknown (404); where it is mounted the gateway
	// needs manage (403). Either way an operate grant never upgrades.
	for _, path := range []string{"/ws/v8/agent?hostId=host-a", "/ws/v8/agent?hostId=host-b"} {
		if code := send(http.MethodGet, path); code != http.StatusForbidden && code != http.StatusNotFound {
			t.Errorf("GET %s status=%d, want refusal", path, code)
		}
	}
	// The member's own host stays reachable at its level, so the refusals
	// above are about the grant, not a broken session.
	if code := send(http.MethodGet, "/ws/v8/files?hostId=host-a"); code != http.StatusSwitchingProtocols {
		t.Fatalf("own host file socket status=%d", code)
	}
}
