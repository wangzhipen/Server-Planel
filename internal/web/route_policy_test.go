package web

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
)

// Every route the gateway serves must have a policy (the gateway refuses a
// route without one), and taking contract routes' permissions from the
// contract must not change any permission the hand-written rules gave.
func TestEveryRegisteredV8RouteHasPolicy(t *testing.T) {
	services := NewTestServices()
	services.HostExec = &hostexec.Executor{}
	server := NewServer(services)
	if server.v8Gateway == nil {
		t.Fatal("gateway was not built")
	}
	checked := 0
	for _, route := range server.v8Gateway.Routes() {
		if !strings.HasPrefix(route.Path, "/api/v8/") {
			continue
		}
		segments := strings.Split(route.Path, "/")
		for index, segment := range segments {
			if strings.HasPrefix(segment, ":") || strings.HasPrefix(segment, "*") {
				segments[index] = "x1"
			}
		}
		path := strings.Join(segments, "/")
		permission, ok := v8RoutePermission(path, route.Method)
		if !ok {
			t.Errorf("%s %s has no gateway policy", route.Method, route.Path)
			continue
		}
		if legacy, legacyOK := handWrittenRoutePermission(path, route.Method); legacyOK && legacy != permission {
			t.Errorf("%s %s: contract says %q, hand-written rule says %q", route.Method, route.Path, permission, legacy)
		}
		checked++
	}
	if checked < 100 {
		t.Fatalf("only %d routes checked", checked)
	}
}
