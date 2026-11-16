package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func handoverEngine(role string, reports []core.Report) *gin.Engine {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "u1", Role: role})
		c.Next()
	})
	RegisterDutyRoutes(engine.Group("/api/v8"), &DutyHandler{Handovers: func(_ context.Context, limit int) ([]core.Report, error) {
		if limit < len(reports) {
			return reports[:limit], nil
		}
		return reports, nil
	}})
	return engine
}

// The handover API: the newest handover and the history, for
// administrators only, and null before the first handover.
func TestHandoverLatestAndHistory(t *testing.T) {
	reports := []core.Report{
		{ID: "r2", Kind: "handover", Title: "交班 11-16", Summary: "一切正常", Content: "需要你决定：0", CreatedAt: time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)},
		{ID: "r1", Kind: "handover", Title: "交班 11-15", Content: "需要你决定：1", CreatedAt: time.Date(2026, 11, 15, 8, 0, 0, 0, time.UTC)},
	}
	engine := handoverEngine("admin", reports)
	record := call(engine, http.MethodGet, "/api/v8/dashboard/handover/latest", "")
	var latest struct {
		Handover map[string]any `json:"handover"`
	}
	if record.Code != http.StatusOK || json.Unmarshal(record.Body.Bytes(), &latest) != nil || latest.Handover["id"] != "r2" || latest.Handover["text"] != "需要你决定：0" {
		t.Fatalf("latest: %d %s", record.Code, record.Body.String())
	}
	record = call(engine, http.MethodGet, "/api/v8/dashboard/handover?limit=5", "")
	var list struct {
		Handovers []map[string]any `json:"handovers"`
	}
	if record.Code != http.StatusOK || json.Unmarshal(record.Body.Bytes(), &list) != nil || len(list.Handovers) != 2 || list.Handovers[1]["id"] != "r1" {
		t.Fatalf("history: %d %s", record.Code, record.Body.String())
	}

	record = call(handoverEngine("admin", nil), http.MethodGet, "/api/v8/dashboard/handover/latest", "")
	if record.Code != http.StatusOK || record.Body.String() != `{"handover":null,"success":true}` {
		t.Fatalf("before the first handover: %d %s", record.Code, record.Body.String())
	}
	for _, role := range []string{"member", "readonly"} {
		for _, path := range []string{"/api/v8/dashboard/handover/latest", "/api/v8/dashboard/handover"} {
			if code := call(handoverEngine(role, reports), http.MethodGet, path, "").Code; code != http.StatusForbidden {
				t.Fatalf("%s %s: %d, want 403", role, path, code)
			}
		}
	}
}
