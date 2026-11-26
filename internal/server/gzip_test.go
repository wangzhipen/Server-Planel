package server

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestGzipMiddlewareCompressesJSONAndSkipsSSE(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(GzipMiddleware())
	r.GET("/api/v8/test", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"payload": strings.Repeat("server-panel-v8-", 64)})
	})
	r.GET("/api/v8/sse", func(c *gin.Context) {
		c.Header("Content-Type", "text/event-stream")
		c.String(http.StatusOK, "data: hello\n\n")
	})

	// 1. JSON with Accept-Encoding: gzip should be compressed.
	req := httptest.NewRequest(http.MethodGet, "/api/v8/test", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding, got %q", rec.Header().Get("Content-Encoding"))
	}
	gr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip reader failed: %v", err)
	}
	body, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || !strings.Contains(string(body), "server-panel-v8-") {
		t.Fatalf("unexpected decoded body: %v %q", err, string(body))
	}

	// 2. SSE should NOT be compressed.
	sseReq := httptest.NewRequest(http.MethodGet, "/api/v8/sse", nil)
	sseReq.Header.Set("Accept-Encoding", "gzip")
	sseRec := httptest.NewRecorder()
	r.ServeHTTP(sseRec, sseReq)
	if sseRec.Header().Get("Content-Encoding") != "" {
		t.Fatalf("expected SSE to skip gzip, got %q", sseRec.Header().Get("Content-Encoding"))
	}
	if !strings.Contains(sseRec.Body.String(), "data: hello") {
		t.Fatalf("unexpected SSE body: %q", sseRec.Body.String())
	}
}
