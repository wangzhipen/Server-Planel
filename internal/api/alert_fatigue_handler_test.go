package api

import (
	"net/http"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func fatigueRouter(role string) *gin.Engine {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	group := router.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: role})
	})
	RegisterAlertFatigueRoutes(group, &AlertCenterHandler{})
	return router
}

func TestAlertFatigueIsForAdmins(t *testing.T) {
	if code, _ := storageCall(fatigueRouter("member"), http.MethodGet, "/api/v8/alert-center/fatigue", ""); code != http.StatusForbidden {
		t.Fatalf("member list: %d", code)
	}
	if code, _ := storageCall(fatigueRouter("member"), http.MethodPost, "/api/v8/alert-center/fatigue/apply", `{"ruleId":"r1"}`); code != http.StatusForbidden {
		t.Fatalf("member apply: %d", code)
	}
	code, body := storageCall(fatigueRouter("admin"), http.MethodGet, "/api/v8/alert-center/fatigue", "")
	if items, _ := body["items"].([]any); code != http.StatusOK || items == nil || len(items) != 0 {
		t.Fatalf("admin without rules: %d %v", code, body)
	}
	if code, _ := storageCall(fatigueRouter("admin"), http.MethodPost, "/api/v8/alert-center/fatigue/apply", `{}`); code != http.StatusBadRequest {
		t.Fatalf("apply without a rule: %d", code)
	}
}
