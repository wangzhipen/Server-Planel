package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func TestAuditVerifyIsForAdministratorsAndReportsABreak(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := migration.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := audit.NewService(audit.NewSQLiteStore(db.Database()))
	for i := 0; i < 3; i++ {
		if err := service.Record(context.Background(), audit.Event{UserID: "u1", Username: "alice", Role: "admin", Action: "host.update", Outcome: "success"}); err != nil {
			t.Fatal(err)
		}
	}
	handler := NewWorkflowHandler(nil, nil, nil, nil, nil, service, nil)
	call := func(role string) (int, map[string]any) {
		engine := gin.New()
		engine.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u1", Role: role})
			c.Next()
		})
		engine.GET("/api/v8/audit/verify", handler.VerifyAudit)
		response := httptest.NewRecorder()
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v8/audit/verify", nil))
		body := map[string]any{}
		_ = json.Unmarshal(response.Body.Bytes(), &body)
		return response.Code, body
	}
	if code, _ := call("member"); code != http.StatusForbidden {
		t.Fatalf("member: %d", code)
	}
	if code, body := call("admin"); code != http.StatusOK || body["intact"] != true || body["checked"] != float64(3) {
		t.Fatalf("intact: %d %v", code, body)
	}
	if _, err := db.Database().Exec("UPDATE audit_events SET message='edited' WHERE chain_seq=2"); err != nil {
		t.Fatal(err)
	}
	if code, body := call("admin"); code != http.StatusOK || body["intact"] != false || body["brokenAt"] != float64(2) {
		t.Fatalf("broken: %d %v", code, body)
	}
	// The failed check is itself on record.
	events, _ := service.List(context.Background(), audit.Filter{Action: "audit.verify", Limit: 5, IncludeSystem: true})
	if len(events) != 1 || events[0].Outcome != "failed" {
		t.Fatalf("audit of the failed check: %+v", events)
	}
}
