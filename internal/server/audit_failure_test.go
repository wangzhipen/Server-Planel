package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestAuditRecordsWhyARequestFailed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var status int
	var reason string
	engine := gin.New()
	engine.Use(AuditMiddleware(func(ctx context.Context, _ Principal, _ *http.Request, code int) {
		status, reason = code, FailureMessage(ctx)
	}))
	engine.GET("/fail", func(c *gin.Context) {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": "docker is not installed on this host"})
	})
	engine.GET("/ok", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"success": true, "message": "fine"}) })

	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/fail", nil))
	if status != http.StatusBadGateway || reason != "docker is not installed on this host" {
		t.Fatalf("status=%d reason=%q", status, reason)
	}
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ok", nil))
	if status != http.StatusOK || reason != "" {
		t.Fatalf("successful request: status=%d reason=%q", status, reason)
	}
}
