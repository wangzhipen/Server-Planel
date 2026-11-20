package server

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

// A 500 keeps its answer to a plain sentence, but the log line carries the
// cause the handler attached (O-03, 2026-11 inspection).
func TestRequestLogCarriesTheCauseOfA500(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	defer slog.SetDefault(previous)
	router := gin.New()
	router.Use(RequestLogMiddleware())
	router.GET("/x", func(c *gin.Context) {
		_ = c.Error(errors.New("pq: relation v8_audit does not exist"))
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "audit unavailable"})
	})
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/x", nil))
	if strings.Contains(recorder.Body.String(), "pq:") {
		t.Fatalf("cause reached the answer: %s", recorder.Body.String())
	}
	line := out.String()
	if !strings.Contains(line, "audit unavailable") || !strings.Contains(line, "relation v8_audit does not exist") {
		t.Fatalf("log line = %s", line)
	}
}
