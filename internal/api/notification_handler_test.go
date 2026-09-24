package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func TestNotificationWebhookRoutesRequireAdministratorInHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, test := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "get", method: http.MethodGet, path: "/api/v8/notifications/webhook"},
		{name: "save", method: http.MethodPut, path: "/api/v8/notifications/webhook", body: `{"enabled":false,"endpoint":""}`},
		{name: "test", method: http.MethodPost, path: "/api/v8/notifications/webhook/test"},
	} {
		t.Run(test.name, func(t *testing.T) {
			engine := gin.New()
			group := engine.Group("/api/v8")
			group.Use(func(c *gin.Context) {
				c.Set("server.panel.principal", server.Principal{ID: "member-1", Role: "member"})
				c.Next()
			})
			RegisterNotificationRoutes(group, NewNotificationHandler(nil))
			recorder := httptest.NewRecorder()
			engine.ServeHTTP(recorder, httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)))
			if recorder.Code != http.StatusForbidden {
				t.Fatalf("member webhook response = %d %s, want 403", recorder.Code, recorder.Body.String())
			}
		})
	}
}
