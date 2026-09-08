package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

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
