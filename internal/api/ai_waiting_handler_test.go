package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// The waiting list answers only for the signed-in user; a made-up or
// someone else's id is a 404, and an L3 change without the second
// confirmation is a 409 the page turns into a second dialog.
func TestWaitingRoutesRefuseUnknownIDs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	service := core.NewService(db, core.Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true})
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: hosts.RoleMember})
		c.Next()
	})
	RegisterAIExtraRoutes(group, &AIExtraHandler{Core: service, Hosts: hostAccessFake{}})

	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/ai/waiting", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"items":[]`) {
		t.Fatalf("empty list: %d %s", record.Code, record.Body.String())
	}
	for _, path := range []string{"/api/v8/ai/waiting/act_unknown/confirm", "/api/v8/ai/waiting/act_unknown/reject"} {
		record = httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"highRisk":true}`)))
		if record.Code != http.StatusNotFound {
			t.Fatalf("%s: %d %s", path, record.Code, record.Body.String())
		}
	}
	for err, want := range map[error]int{core.ErrWaitingL3: http.StatusConflict, core.ErrActionDenied: http.StatusNotFound, core.ErrHostAIOff: http.StatusForbidden, core.ErrHostAIReadOnly: http.StatusForbidden} {
		record = httptest.NewRecorder()
		c, _ := gin.CreateTestContext(record)
		writeWaitingError(c, err)
		if record.Code != want {
			t.Fatalf("%v: %d, want %d", err, record.Code, want)
		}
	}
}
