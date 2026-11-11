package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

type memorySettings map[string]string

func (m memorySettings) Get(_ context.Context, key string) (string, bool, error) {
	value, ok := m[key]
	return value, ok, nil
}

func (m memorySettings) SetMany(_ context.Context, values map[string]string) error {
	for key, value := range values {
		m[key] = value
	}
	return nil
}

func onboardingCaller(t *testing.T, access *hosts.AccessResolver) (func(role, method, body string) (int, map[string]any), *audit.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	db, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	auditService := audit.NewService(audit.NewSQLiteStore(db.Database()))
	handler := NewWorkflowHandler(nil, nil, nil, nil, access, auditService, settings.NewService(memorySettings{}))
	return func(role, method, body string) (int, map[string]any) {
		engine := gin.New()
		engine.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u1", Username: "alice", Role: role})
			c.Next()
		})
		engine.GET("/api/v8/onboarding", handler.GetOnboarding)
		engine.PUT("/api/v8/onboarding", handler.SaveOnboarding)
		request := httptest.NewRequest(method, "/api/v8/onboarding", strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, request)
		decoded := map[string]any{}
		_ = json.Unmarshal(response.Body.Bytes(), &decoded)
		return response.Code, decoded
	}, auditService
}

func TestANewPanelStartsTheWizardUntilItIsFinishedOrSkipped(t *testing.T) {
	call, auditService := onboardingCaller(t, hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil))
	if code, _ := call("member", http.MethodGet, ""); code != http.StatusForbidden {
		t.Fatalf("member read: %d", code)
	}
	if code, _ := call("member", http.MethodPut, `{"state":"done"}`); code != http.StatusForbidden {
		t.Fatalf("member write: %d", code)
	}
	if code, body := call("admin", http.MethodGet, ""); code != http.StatusOK || body["state"] != "pending" {
		t.Fatalf("new panel: %d %v", code, body)
	}
	for _, bad := range []string{`{"state":"maybe"}`, `{}`, `not json`} {
		if code, _ := call("admin", http.MethodPut, bad); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if code, body := call("admin", http.MethodPut, `{"state":"skipped"}`); code != http.StatusOK || body["state"] != "skipped" || body["updatedBy"] != "alice" {
		t.Fatalf("skip: %d %v", code, body)
	}
	if _, body := call("admin", http.MethodGet, ""); body["state"] != "skipped" || body["updatedAt"] == nil {
		t.Fatalf("after skipping: %v", body)
	}
	events, _ := auditService.List(context.Background(), audit.Filter{Action: "onboarding.update", Limit: 5, IncludeSystem: true})
	if len(events) != 1 || events[0].Target != "skipped" {
		t.Fatalf("audit: %+v", events)
	}
}

// A panel that managed hosts before the wizard existed is not pushed into it
// after an upgrade, but an administrator can still start it again.
func TestAnExistingPanelIsNotPushedIntoTheWizard(t *testing.T) {
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "host-1", ConnectionMode: "agent", Enabled: true}), nil)
	call, _ := onboardingCaller(t, access)
	if _, body := call("admin", http.MethodGet, ""); body["state"] != "done" {
		t.Fatalf("existing panel: %v", body)
	}
	if code, body := call("admin", http.MethodPut, `{"state":"pending"}`); code != http.StatusOK || body["state"] != "pending" {
		t.Fatalf("reopen: %d %v", code, body)
	}
	if _, body := call("admin", http.MethodGet, ""); body["state"] != "pending" {
		t.Fatalf("after reopening: %v", body)
	}
}
