package web

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestVMLabConsoleRouteParsingIsExact(t *testing.T) {
	want := "00000000-0000-4000-8000-000000000001"
	for _, item := range []struct {
		path string
		want string
	}{{"/ws/v8/vmlab/instances/" + want + "/console", want}, {"/ws/v8/vmlab/instances/../console", ".."}, {"/ws/v8/vmlab/instances/" + want + "/console/extra", ""}, {"/ws/v8/vmlab/instances/" + want, ""}} {
		if got := vmlabConsoleInstanceID(item.path); got != item.want {
			t.Errorf("vmlabConsoleInstanceID(%q)=%q want %q", item.path, got, item.want)
		}
	}
}

func TestVMLabConsoleOriginMustMatchRequestHost(t *testing.T) {
	request := httptest.NewRequest("GET", "http://panel.example.test/ws/v8/vmlab/instances/id/console", nil)
	request.Header.Set("Origin", "https://panel.example.test")
	if !sameVMLabConsoleOrigin(request) {
		t.Fatal("same-host HTTPS origin behind a TLS-terminating proxy should be accepted")
	}
	request.Header.Set("Origin", "https://attacker.example.test")
	if sameVMLabConsoleOrigin(request) {
		t.Fatal("cross-origin VM console request was accepted")
	}
}

func TestV8WebSocketUserRequiresAuthenticatedContext(t *testing.T) {
	if _, ok := v8WebSocketUser(context.Background()); ok {
		t.Fatal("missing WebSocket user context was accepted")
	}
	ctx := context.WithValue(context.Background(), v8WebSocketUserKey{}, hosts.User{ID: "u1", Role: "member"})
	if user, ok := v8WebSocketUser(ctx); !ok || user.ID != "u1" || user.Role != "member" {
		t.Fatalf("authenticated WebSocket user=(%+v,%v)", user, ok)
	}
}

func TestVMLabConsoleLimiterBoundsPerInstanceAndTotalSessions(t *testing.T) {
	limiter := newVMLabConsoleLimiter(2, 3)
	if !limiter.acquire("vm-a") || !limiter.acquire("vm-a") || limiter.acquire("vm-a") {
		t.Fatal("per-instance console session bound was not enforced")
	}
	if !limiter.acquire("vm-b") || limiter.acquire("vm-c") {
		t.Fatal("total console session bound was not enforced")
	}
	limiter.release("vm-a")
	if !limiter.acquire("vm-c") {
		t.Fatal("console capacity did not return after a session closed")
	}
	limiter.release("vm-a")
	limiter.release("vm-b")
	limiter.release("vm-c")
	if limiter.total != 0 || len(limiter.active) != 0 {
		t.Fatalf("session state remained after release: total=%d active=%v", limiter.total, limiter.active)
	}
}
