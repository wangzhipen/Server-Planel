package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/restoredrill"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

func drillEngine(t *testing.T, role string) (*gin.Engine, *backupcenter.Service) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	repository := backupcenter.NewMemoryRepository(dir)
	center := backupcenter.NewService(repository, dir, nil, nil)
	center.DrillStore = backupcenter.NewMemoryDrillStore()
	now := time.Now()
	policy := backupcenter.Policy{ID: "pol-site", Name: "site", Source: backupcenter.Source{ID: "src", Kind: backupcenter.SourceFiles, HostID: "h1", Path: "/var/www/site"}, Schedule: "daily", Enabled: true, CreatedAt: now, UpdatedAt: now}
	if err := repository.SavePolicy(context.Background(), policy); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", v8server.Principal{ID: "u1", Role: role})
		c.Next()
	})
	group := engine.Group("/api/v8")
	RegisterBackupRoutes(group, NewBackupHandler(center))
	RegisterBackupDrillRoutes(group, &BackupDrillHandler{Service: center, Runner: &restoredrill.Runner{Backups: restoredrill.Center{Service: center}}})
	return engine, center
}

func call(engine *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	record := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	return record
}

func TestDrillRoutesAreForAdministrators(t *testing.T) {
	engine, _ := drillEngine(t, "member")
	for _, route := range [][2]string{{"POST", "/api/v8/backups/policies/pol-site/drills"}, {"GET", "/api/v8/backups/policies/pol-site/drills"}, {"GET", "/api/v8/backups/drills/drill-1"}, {"POST", "/api/v8/backups/drills/drill-1/cancel"}, {"POST", "/api/v8/backups/drills/drill-1/cleanup"}, {"GET", "/api/v8/backups/drill-sandboxes"}} {
		if record := call(engine, route[0], route[1], `{"mode":"vm"}`); record.Code != http.StatusForbidden {
			t.Errorf("%s %s: %d", route[0], route[1], record.Code)
		}
	}
}

func TestDrillRunSkipsWithoutASandboxAndRejectsUnknownModes(t *testing.T) {
	engine, center := drillEngine(t, "admin")
	if record := call(engine, "POST", "/api/v8/backups/policies/pol-site/drills", `{"mode":"teleport"}`); record.Code != http.StatusBadRequest {
		t.Fatalf("unknown mode: %d", record.Code)
	}
	record := call(engine, "POST", "/api/v8/backups/policies/pol-site/drills", `{"mode":"vm"}`)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"status":"skipped"`) || !strings.Contains(record.Body.String(), `"skip":"no_backup"`) {
		t.Fatalf("vm drill without a backup: %d %s", record.Code, record.Body.String())
	}
	if record := call(engine, "GET", "/api/v8/backups/drill-sandboxes", ""); record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"sandboxes":[]`) {
		t.Fatalf("sandboxes: %d %s", record.Code, record.Body.String())
	}
	if record := call(engine, "GET", "/api/v8/backups/drills/nope", ""); record.Code != http.StatusNotFound {
		t.Fatalf("missing drill: %d", record.Code)
	}
	if record := call(engine, "POST", "/api/v8/backups/drills/nope/cancel", ""); record.Code != http.StatusNotFound {
		t.Fatalf("cancel a missing drill: %d", record.Code)
	}
	drills, _ := center.RecentDrills(context.Background(), "pol-site", 10)
	if len(drills) != 1 || drills[0].Status != backupcenter.DrillSkipped {
		t.Fatalf("drills %+v", drills)
	}
}

// The recovery card's badge reads lastRealRestore from the protection list.
func TestProtectionCarriesTheLastRealRestore(t *testing.T) {
	engine, center := drillEngine(t, "admin")
	now := time.Now()
	_ = center.SaveDrillReport(context.Background(), backupcenter.Drill{ID: "drill-pass", PolicyID: "pol-site", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillPassed, OK: true, At: now.Add(-48 * time.Hour), RecoveryMs: 420000})
	_ = center.SaveDrillReport(context.Background(), backupcenter.Drill{ID: "drill-cancel", PolicyID: "pol-site", Mode: backupcenter.DrillModeVM, Status: backupcenter.DrillCancelled, At: now.Add(-time.Hour)})
	_ = center.SaveDrillReport(context.Background(), backupcenter.Drill{ID: "drill-arch", PolicyID: "pol-site", Mode: backupcenter.DrillModeArchive, Status: backupcenter.DrillPassed, OK: true, At: now.Add(-3 * time.Hour)})
	record := call(engine, "GET", "/api/v8/backups/protection", "")
	var body struct {
		Protection []struct {
			LastDrill       *backupcenter.Drill `json:"lastDrill"`
			LastRealRestore *backupcenter.Drill `json:"lastRealRestore"`
		} `json:"protection"`
	}
	if err := json.Unmarshal(record.Body.Bytes(), &body); err != nil || len(body.Protection) != 1 {
		t.Fatalf("%d %s", record.Code, record.Body.String())
	}
	item := body.Protection[0]
	if item.LastRealRestore == nil || item.LastRealRestore.ID != "drill-pass" || item.LastRealRestore.RecoveryMs != 420000 {
		t.Fatalf("lastRealRestore %+v", item.LastRealRestore)
	}
	// A cancelled drill is not a failed one: the last drill stays the archive check.
	if item.LastDrill == nil || item.LastDrill.ID != "drill-arch" {
		t.Fatalf("lastDrill %+v", item.LastDrill)
	}
}
