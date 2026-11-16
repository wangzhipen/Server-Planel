package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func dutyCaller(t *testing.T, service *duty.Service) func(role, method, path, body string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	handler := &DutyHandler{Duty: service, CanHost: func(user hosts.User, hostID string) bool { return hostID == "h1" }}
	return func(role, method, path, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u-" + role, Username: role, Role: role})
			c.Next()
		})
		RegisterDutyRoutes(group, handler)
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		out := map[string]any{}
		_ = json.Unmarshal(recorder.Body.Bytes(), &out)
		return recorder.Code, out
	}
}

func TestDutyRoutes(t *testing.T) {
	near := duty.New(duty.GroupDecide, duty.KindProbeDown, "probe:p1:2026-11-16T10:00:00Z", map[string]string{"name": "site"})
	near.Ref.HostID = "h1"
	far := duty.New(duty.GroupDecide, duty.KindProbeDown, "probe:p2", map[string]string{"name": "other"})
	far.Ref.HostID = "h2"
	service := &duty.Service{State: duty.NewMemoryStateStore(), Sources: []duty.Source{{Name: "probes", Read: func(context.Context, time.Time) ([]duty.Item, error) {
		return []duty.Item{near, far}, nil
	}}}}
	call := dutyCaller(t, service)

	code, body := call("member", http.MethodGet, "/api/v8/dashboard/duty", "")
	if code != http.StatusOK {
		t.Fatalf("feed = %d %v", code, body)
	}
	groups := body["groups"].([]any)
	decide := groups[0].(map[string]any)
	if decide["total"].(float64) != 1 {
		t.Fatalf("member sees another host's item: %v", decide)
	}

	path := "/api/v8/dashboard/duty/" + url.PathEscape(near.Key) + "/snooze"
	if code, body = call("readonly", http.MethodPost, path, ""); code != http.StatusForbidden {
		t.Fatalf("read-only snooze = %d %v", code, body)
	}
	if code, body = call("member", http.MethodPost, "/api/v8/dashboard/duty/probe:p2/dismiss", `{"reason":"x"}`); code != http.StatusNotFound {
		t.Fatalf("dismissing another host's item = %d %v", code, body)
	}
	if code, body = call("member", http.MethodPost, "/api/v8/dashboard/duty/probe:p1/dismiss", `{"reason":`); code != http.StatusBadRequest {
		t.Fatalf("bad body = %d %v", code, body)
	}
	if code, body = call("member", http.MethodPost, path, ""); code != http.StatusOK {
		t.Fatalf("snooze = %d %v", code, body)
	}
	if state := body["state"].(map[string]any); state["by"] != "u-member" {
		t.Fatalf("state = %v", state)
	}
	code, body = call("admin", http.MethodGet, "/api/v8/dashboard/duty", "")
	if decide := body["groups"].([]any)[0].(map[string]any); code != http.StatusOK || decide["total"].(float64) != 1 {
		t.Fatalf("after a member's snooze the admin sees %v", decide)
	}

	unavailable := dutyCaller(t, nil)
	if code, _ = unavailable("admin", http.MethodGet, "/api/v8/dashboard/duty", ""); code != http.StatusServiceUnavailable {
		t.Fatalf("no service = %d", code)
	}
}
