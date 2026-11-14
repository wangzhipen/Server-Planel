package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/clientdiag"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func TestClientDiagnosticsUploadListDownloadDelete(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler := &ClientDiagnosticsHandler{Store: &clientdiag.Store{Dir: t.TempDir()}}
	serve := func(method, path string, body []byte) *httptest.ResponseRecorder {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "u1", Username: "alice", Role: "admin"})
			c.Next()
		})
		RegisterClientDiagnosticsRoutes(group, handler)
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(method, path, bytes.NewReader(body)))
		return record
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	entry, _ := writer.Create("summary.txt")
	_, _ = entry.Write([]byte("Server Panel 2.0.387"))
	writer.Close()

	record := serve(http.MethodPost, "/api/v8/desktop-diagnostics?note=slow", buffer.Bytes())
	if record.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", record.Code, record.Body)
	}
	var uploaded struct {
		Diagnostics clientdiag.Entry `json:"diagnostics"`
	}
	_ = json.Unmarshal(record.Body.Bytes(), &uploaded)
	if uploaded.Diagnostics.Username != "alice" || uploaded.Diagnostics.Note != "slow" {
		t.Fatalf("uploaded %+v", uploaded.Diagnostics)
	}
	if record := serve(http.MethodPost, "/api/v8/desktop-diagnostics", []byte("not a zip")); record.Code != http.StatusBadRequest {
		t.Fatalf("junk upload: %d", record.Code)
	}
	if record := serve(http.MethodPost, "/api/v8/desktop-diagnostics", bytes.Repeat([]byte("x"), clientdiag.MaxFile+100)); record.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized upload: %d", record.Code)
	}
	if record := serve(http.MethodGet, "/api/v8/desktop-diagnostics", nil); record.Code != http.StatusOK || !bytes.Contains(record.Body.Bytes(), []byte(uploaded.Diagnostics.ID)) || !bytes.Contains(record.Body.Bytes(), []byte(`"retentionDays":14`)) {
		t.Fatalf("list: %d %s", record.Code, record.Body)
	}
	file := serve(http.MethodGet, "/api/v8/desktop-diagnostics/"+uploaded.Diagnostics.ID+"/file", nil)
	if file.Code != http.StatusOK || file.Header().Get("Content-Type") != "application/zip" || !bytes.HasPrefix(file.Body.Bytes(), []byte("PK")) {
		t.Fatalf("download: %d %v", file.Code, file.Header())
	}
	if record := serve(http.MethodGet, "/api/v8/desktop-diagnostics/nope/file", nil); record.Code != http.StatusNotFound {
		t.Fatalf("unknown id: %d", record.Code)
	}
	if record := serve(http.MethodDelete, "/api/v8/desktop-diagnostics/"+uploaded.Diagnostics.ID, nil); record.Code != http.StatusOK {
		t.Fatalf("delete: %d", record.Code)
	}
	if record := serve(http.MethodDelete, "/api/v8/desktop-diagnostics/"+uploaded.Diagnostics.ID, nil); record.Code != http.StatusNotFound {
		t.Fatalf("delete twice: %d", record.Code)
	}
	unconfigured := &ClientDiagnosticsHandler{}
	handler = unconfigured
	if record := serve(http.MethodGet, "/api/v8/desktop-diagnostics", nil); record.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: %d", record.Code)
	}
}
