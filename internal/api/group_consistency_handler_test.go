package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostcompare"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type memoryGroupChecks map[string]hostcompare.GroupCheck

func (m memoryGroupChecks) Get(_ context.Context, id string) (hostcompare.GroupCheck, error) {
	check, ok := m[id]
	if !ok {
		check = hostcompare.GroupCheck{GroupID: id, Outliers: []hostcompare.Outlier{}}
	}
	return check, nil
}
func (m memoryGroupChecks) List(context.Context) ([]hostcompare.GroupCheck, error) { return nil, nil }
func (m memoryGroupChecks) SetEnabled(ctx context.Context, id string, enabled bool) (hostcompare.GroupCheck, error) {
	check, _ := m.Get(ctx, id)
	check.Enabled = enabled
	m[id] = check
	return check, nil
}
func (m memoryGroupChecks) SaveResult(_ context.Context, check hostcompare.GroupCheck) error {
	m[check.GroupID] = check
	return nil
}

func TestGroupConsistencySwitchChecksAtOnce(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := memoryGroupChecks{}
	runs := 0
	handler := &GroupConsistencyHandler{
		Store:       store,
		GroupExists: func(_ context.Context, id string) bool { return id == "g1" },
		Run: func(ctx context.Context, id string) (hostcompare.GroupCheck, error) {
			runs++
			check, _ := store.Get(ctx, id)
			at := time.Now()
			check.CheckedAt, check.Hosts = &at, 3
			check.Outliers = []hostcompare.Outlier{{HostID: "h3", Count: 1}}
			return check, store.SaveResult(ctx, check)
		},
	}
	call := func(role, method, path, body string) (int, map[string]any) {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u-" + role, Username: role, Role: role})
			c.Next()
		})
		RegisterGroupConsistencyRoutes(group, handler)
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		recorder := httptest.NewRecorder()
		engine.ServeHTTP(recorder, request)
		out := map[string]any{}
		_ = json.Unmarshal(recorder.Body.Bytes(), &out)
		return recorder.Code, out
	}
	if code, _ := call("operator", http.MethodGet, "/api/v8/host-groups/g1/consistency", ""); code != http.StatusForbidden {
		t.Fatalf("operator: %d", code)
	}
	if code, _ := call("admin", http.MethodGet, "/api/v8/host-groups/nope/consistency", ""); code != http.StatusNotFound {
		t.Fatalf("unknown group: %d", code)
	}
	code, body := call("admin", http.MethodPut, "/api/v8/host-groups/g1/consistency", `{"enabled":true}`)
	check, _ := body["check"].(map[string]any)
	if code != http.StatusOK || runs != 1 || check["enabled"] != true || check["hosts"] != float64(3) {
		t.Fatalf("enable: %d %v runs=%d", code, body, runs)
	}
	if code, _ := call("admin", http.MethodPut, "/api/v8/host-groups/g1/consistency", `{"enabled":false}`); code != http.StatusOK || runs != 1 || store["g1"].Enabled {
		t.Fatalf("disable: %d runs=%d", code, runs)
	}
	if code, _ := call("admin", http.MethodPost, "/api/v8/host-groups/g1/consistency/check", ""); code != http.StatusOK || runs != 2 {
		t.Fatalf("check now: %d runs=%d", code, runs)
	}
}
