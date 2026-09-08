package web

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestV8RequestHostIDUsesTypedClientSources(t *testing.T) {
	pathRequest := httptest.NewRequest(http.MethodGet, "/api/v8/hosts/host-path/capabilities", nil)
	if got := v8RequestHostID(pathRequest); got != "host-path" {
		t.Fatalf("path host id=%q, want host-path", got)
	}
	queryRequest := httptest.NewRequest(http.MethodGet, "/api/v8/software/installed?hostId=host-query", nil)
	if got := v8RequestHostID(queryRequest); got != "host-query" {
		t.Fatalf("query host id=%q, want host-query", got)
	}
	bodyRequest := httptest.NewRequest(http.MethodPost, "/api/v8/software/tasks", bytes.NewBufferString(`{"hostId":"host-body"}`))
	if got := v8RequestHostID(bodyRequest); got != "host-body" {
		t.Fatalf("body host id=%q, want host-body", got)
	}
	decoded := make([]byte, len(`{"hostId":"host-body"}`))
	if _, err := bodyRequest.Body.Read(decoded); err != nil {
		t.Fatalf("restored request body read: %v", err)
	}
	if string(decoded) != `{"hostId":"host-body"}` {
		t.Fatalf("restored body=%q, want original JSON", decoded)
	}
}

func TestV8GatewayPolicyFailsClosedForUnknownRoutes(t *testing.T) {
	if _, ok := v8RoutePermission("/api/v8/unknown", http.MethodGet); ok {
		t.Fatal("unknown V8 route received a Gateway policy")
	}
	if _, ok := v8RoutePermission("/api/v8/session", http.MethodPost); ok {
		t.Fatal("unsupported session method received a Gateway policy")
	}
	if _, ok := v8RoutePermission("/api/v8/hosts/host-1/unknown", http.MethodGet); ok {
		t.Fatal("unknown host subroute received a Gateway policy")
	}
	if permission, ok := v8RoutePermission("/api/v8/agent/enrollment-token", http.MethodPost); !ok || permission != "admin" {
		t.Fatalf("agent enrollment policy=%q covered=%v, want admin", permission, ok)
	}
	if permission, ok := v8RoutePermission("/api/v8/agent/windows/bootstrap.ps1", http.MethodGet); !ok || permission != "admin" {
		t.Fatalf("agent bootstrap policy=%q covered=%v, want admin", permission, ok)
	}
	for _, test := range []struct{ path, method, permission string }{
		{"/api/v8/tasks", http.MethodGet, "authenticated"},
		{"/api/v8/tasks/task-1/cancel", http.MethodPost, "authenticated"},
		{"/api/v8/transfers", http.MethodPost, "authenticated"},
		{"/api/v8/users", http.MethodGet, "admin"},
		{"/api/v8/settings/panel", http.MethodPut, "admin"},
		{"/api/v8/software/catalog", http.MethodGet, "authenticated"},
		{"/api/v8/software/installed", http.MethodGet, "host-access"},
		{"/api/v8/software/tasks/task-1/cancel", http.MethodPost, "authenticated"},
		{"/api/v8/hosts/host-1/database/databases", http.MethodGet, "host-access"},
		{"/api/v8/hosts/host-1/database/databases", http.MethodPost, "host-access"},
		{"/api/v8/hosts/host-1/database/databases/example", http.MethodDelete, "host-access"},
		{"/api/v8/hosts/host-1/database/users", http.MethodGet, "host-access"},
		{"/api/v8/hosts/host-1/database/users/alice/password", http.MethodPut, "host-access"},
		{"/api/v8/hosts/host-1/database/users/alice/permissions", http.MethodGet, "host-access"},
		{"/api/v8/hosts/host-1/database/users/alice/permissions", http.MethodPost, "host-access"},
		{"/api/v8/hosts/host-1/database/backup", http.MethodPost, "host-access"},
		{"/api/v8/hosts/host-1/database/restore", http.MethodPost, "host-access"},
		{"/api/v8/hosts/host-1/database/backups", http.MethodGet, "host-access"},
		{"/api/v8/hosts/host-1/database/backups/backup-1/download", http.MethodGet, "host-access"},
		{"/api/v8/hosts/host-1/database/backups/backup-1", http.MethodDelete, "host-access"},
	} {
		if permission, ok := v8RoutePermission(test.path, test.method); !ok || permission != test.permission {
			t.Fatalf("workflow policy %s %s=%q covered=%v, want %s", test.method, test.path, permission, ok, test.permission)
		}
	}
	for _, test := range []struct{ path, method string }{
		{"/api/v8/hosts/host-1/database/unknown", http.MethodGet},
		{"/api/v8/hosts/host-1/database/databases", http.MethodDelete},
		{"/api/v8/hosts/host-1/database/databases/", http.MethodDelete},
		{"/api/v8/hosts/host-1/database/users/alice/unknown", http.MethodPost},
		{"/api/v8/hosts/host-1/database/backups/backup-1", http.MethodGet},
	} {
		if _, ok := v8RoutePermission(test.path, test.method); ok {
			t.Fatalf("unsupported database route %s %s received a Gateway policy", test.method, test.path)
		}
	}
	for _, path := range []string{"/api/v8/core/credentials", "/api/v8/core/users", "/api/v8/core/settings"} {
		if _, ok := v8RoutePermission(path, http.MethodGet); ok {
			t.Fatalf("sensitive compatibility route %s must fail closed", path)
		}
	}
}

func TestV8WebSocketGuardRequiresUpgradeAndPublishesContractHeaders(t *testing.T) {
	server := NewServer(NewTestServices())
	called := false
	next := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		called = true
		writer.WriteHeader(http.StatusSwitchingProtocols)
	})
	guard := server.v8WebSocketGuard(next)
	plain := httptest.NewRecorder()
	guard.ServeHTTP(plain, httptest.NewRequest(http.MethodGet, "/ws/v8/terminal?hostId=host-1", nil))
	if plain.Code != http.StatusUpgradeRequired || called {
		t.Fatalf("plain request status=%d called=%v, want 426 and no handler call", plain.Code, called)
	}

	request := httptest.NewRequest(http.MethodGet, "/ws/v8/terminal?hostId=host-1", nil)
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Connection", "Upgrade")
	// The test services have no authentication store, so the guard should stop
	// at authentication after validating the upgrade boundary. The contract
	// headers are still set before any protocol handler can run.
	response := httptest.NewRecorder()
	guard.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable && response.Code != http.StatusUnauthorized {
		t.Fatalf("upgraded admission status=%d body=%s", response.Code, response.Body.String())
	}
	if response.Header().Get("X-API-Version") != "v8" || response.Header().Get("X-Request-ID") == "" {
		t.Fatalf("missing V8 admission headers: %#v", response.Header())
	}
}

func TestV8AgentGuardAddsContractAndRejectsMismatch(t *testing.T) {
	server := NewServer(NewTestServices())
	called := false
	guard := server.v8AgentGuard(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		called = true
		writer.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodPost, "/agent/v8/heartbeat", nil)
	response := httptest.NewRecorder()
	guard.ServeHTTP(response, request)
	if response.Code != http.StatusNoContent || !called || response.Header().Get("X-API-Version") != "v8" || response.Header().Get("X-Request-ID") == "" {
		t.Fatalf("agent admission status=%d called=%v headers=%#v", response.Code, called, response.Header())
	}
	mismatch := httptest.NewRequest(http.MethodPost, "/agent/v8/heartbeat", nil)
	mismatch.Header.Set("X-API-Contract-Hash", "wrong")
	response = httptest.NewRecorder()
	guard.ServeHTTP(response, mismatch)
	if response.Code != http.StatusConflict || called != true {
		t.Fatalf("mismatch status=%d called=%v", response.Code, called)
	}
}
