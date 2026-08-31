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
}
