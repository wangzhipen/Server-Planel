package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
)

// The heavy modules (Kubernetes, VM lab, MCP, plugins) are hidden until an
// administrator turns them on: every account reads the switches, only an
// administrator changes them, and the change is kept for every device.
func TestPanelModulesDefaultOffAndOnlyAnAdminChangesThem(t *testing.T) {
	store := auth.NewMemoryStore()
	store.AddUser(auth.User{ID: "admin-1", Username: "admin", Role: "admin", Password: "correct-password", Enabled: true})
	store.AddUser(auth.User{ID: "member-1", Username: "member", Role: "member", Password: "member-password", Enabled: true})
	services := NewTestServices()
	services.Auth = auth.NewService(store, time.Hour)
	kept := gateStore{}
	services.Settings = settings.NewService(kept)
	server := NewServer(services)
	login := func(user, password string) string {
		session, _, err := services.Auth.Login(context.Background(), user, password)
		if err != nil {
			t.Fatal(err)
		}
		return session.Token
	}
	admin, member := login("admin", "correct-password"), login("member", "member-password")
	call := func(token, method string, body any) (int, settings.Modules) {
		raw, _ := json.Marshal(body)
		request := httptest.NewRequest(method, "/api/v8/settings/modules", bytes.NewReader(raw))
		request.Header.Set("Content-Type", "application/json")
		request.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		response := httptest.NewRecorder()
		server.ServeHTTP(response, request)
		var payload struct {
			Modules settings.Modules `json:"modules"`
		}
		_ = json.Unmarshal(response.Body.Bytes(), &payload)
		return response.Code, payload.Modules
	}

	for name, token := range map[string]string{"admin": admin, "member": member} {
		if code, modules := call(token, http.MethodGet, nil); code != http.StatusOK || modules != (settings.Modules{}) {
			t.Fatalf("%s default read: %d %+v, want 200 and all off", name, code, modules)
		}
	}
	on := map[string]any{"modules": map[string]bool{"k8s": true, "vmlab": false, "mcp": true, "plugins": false}}
	if code, _ := call(member, http.MethodPut, on); code != http.StatusForbidden {
		t.Fatalf("member change: %d, want 403", code)
	}
	if _, saved := kept["ui.modules"]; saved {
		t.Fatal("a refused change was stored")
	}
	if code, _ := call(admin, http.MethodPut, map[string]any{}); code != http.StatusBadRequest {
		t.Fatalf("change without modules: %d, want 400", code)
	}
	want := settings.Modules{K8s: true, MCP: true}
	if code, modules := call(admin, http.MethodPut, on); code != http.StatusOK || modules != want {
		t.Fatalf("admin change: %d %+v", code, modules)
	}
	// Kept on the server: a new server over the same store (another device,
	// a restart) reads the same switches, and so does a member.
	server = NewServer(services)
	if code, modules := call(member, http.MethodGet, nil); code != http.StatusOK || modules != want {
		t.Fatalf("member read after change: %d %+v, want %+v", code, modules, want)
	}
}
