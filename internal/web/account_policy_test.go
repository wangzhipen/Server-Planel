package web

import (
	"net/http"
	"testing"
)

func TestReadOnlyAccountsOnlyReadAndUseTheirAccount(t *testing.T) {
	allowed := []struct{ path, method string }{
		{"/api/v8/hosts", http.MethodGet},
		{"/api/v8/account/password", http.MethodPut},
		{"/api/v8/ai/chat", http.MethodPost},
		{"/api/v8/notifications/read-all", http.MethodPost},
	}
	for _, item := range allowed {
		if !readOnlyAllowed(item.path, item.method) {
			t.Fatalf("%s %s should be allowed", item.method, item.path)
		}
	}
	denied := []struct{ path, method string }{
		{"/ws/v8/terminal", http.MethodGet},
		{"/ws/v8/files", http.MethodGet},
		{"/ws/v8/desktop/abc", http.MethodGet},
		{"/api/v8/hosts/h1/services/nginx/restart", http.MethodPost},
		{"/api/v8/hosts/h1/database/test", http.MethodPost},
		{"/api/v8/ai/actions/confirm", http.MethodPost},
		{"/api/v8/accountx", http.MethodPost},
	}
	for _, item := range denied {
		if readOnlyAllowed(item.path, item.method) {
			t.Fatalf("%s %s must be denied", item.method, item.path)
		}
	}
}

func TestRestrictedAccountsOnlyReachAccountRoutes(t *testing.T) {
	for _, path := range []string{"/api/v8/session", "/api/v8/account", "/api/v8/account/password", "/api/v8/account/mfa/setup"} {
		if !restrictedAccountAllowed(path) {
			t.Fatalf("%s should be reachable", path)
		}
	}
	for _, path := range []string{"/api/v8/hosts", "/api/v8/users", "/ws/v8/terminal"} {
		if restrictedAccountAllowed(path) {
			t.Fatalf("%s must wait for the password change", path)
		}
	}
}

func TestContractDrivenPermissionsFollowTheContract(t *testing.T) {
	cases := []struct{ path, method, want string }{
		{"/api/v8/account", http.MethodGet, "authenticated"},
		{"/api/v8/account/sessions/abc", http.MethodDelete, "authenticated"},
		{"/api/v8/users/batch", http.MethodPost, "admin"},
		{"/api/v8/users/u1/sessions/s1", http.MethodDelete, "admin"},
		{"/api/v8/users/invites", http.MethodGet, "admin"},
		{"/api/v8/users/invites", http.MethodPost, "admin"},
		{"/api/v8/users/invites/inv_1", http.MethodDelete, "admin"},
		{"/api/v8/host-groups", http.MethodGet, "authenticated"},
		{"/api/v8/host-groups/g1", http.MethodDelete, "admin"},
		{"/api/v8/hosts/h1/meta", http.MethodPut, "admin"},
		{"/api/v8/settings/security", http.MethodPut, "admin"},
		{"/api/v8/hosts/h1/database/test", http.MethodPost, "host-access"},
	}
	for _, item := range cases {
		got, ok := v8RoutePermission(item.path, item.method)
		if !ok || got != item.want {
			t.Fatalf("%s %s => %q %v, want %q", item.method, item.path, got, ok, item.want)
		}
	}
	if _, ok := v8RoutePermission("/api/v8/users//sessions", http.MethodGet); ok {
		t.Fatal("empty path parameter must not match")
	}
}
