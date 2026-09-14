package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/gin-gonic/gin"
)

func TestDiagnosticsSQLiteReturnsBoundedMetrics(t *testing.T) {
	gin.SetMode(gin.TestMode)
	databasePath := filepath.Join(t.TempDir(), "panel.db")
	database, err := migration.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	router := gin.New()
	RegisterDiagnosticsRoutes(router.Group("/api/v8"), NewDiagnosticsHandler(database.Database(), databasePath))
	record := httptest.NewRecorder()
	router.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/diagnostics/sqlite", nil))
	if record.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", record.Code, record.Body.String())
	}
	var body struct {
		Success           bool `json:"success"`
		PageCount         int  `json:"pageCount"`
		DatabaseBytes     int  `json:"databaseBytes"`
		WalAutoCheckpoint int  `json:"walAutoCheckpointPages"`
		TaskRows          int  `json:"taskRows"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Success || body.PageCount == 0 || body.DatabaseBytes == 0 || body.WalAutoCheckpoint <= 0 || body.TaskRows < 0 {
		t.Fatalf("diagnostics=%+v", body)
	}
}
