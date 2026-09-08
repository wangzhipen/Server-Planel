package web

import (
	"net/http"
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
