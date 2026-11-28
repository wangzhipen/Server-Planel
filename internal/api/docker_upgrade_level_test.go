package api

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

// /docker routes pass the gateway at view level, so replacing a container
// checks for operate itself: a view grant ends before anything is sent.
func TestDockerUpgradeNeedsOperateGrant(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "grants.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"CREATE TABLE user_host_permissions(user_id TEXT,host_id TEXT,level TEXT,expires_at TEXT)",
		"CREATE TABLE user_host_access(user_id TEXT,host_id TEXT)",
		"CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, address TEXT, ssh_port INTEGER, rdp_port INTEGER, os TEXT, environment TEXT, monitor_type TEXT, connection_mode TEXT, credential_id TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT)",
		"INSERT INTO hosts VALUES ('h','h','10.0.0.1',22,3389,'linux','','','agent',NULL,1,'','')",
		"INSERT INTO user_host_permissions VALUES ('m','h','view','')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	handler := &PanelEnhancementsHandler{Exec: &hostexec.Executor{}, Hosts: hosts.NewSQLiteAccessResolver(db)}
	call := func() int {
		engine := gin.New()
		group := engine.Group("/api/v8")
		group.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: "m", Username: "m", Role: "member"})
		})
		RegisterPanelEnhancementRoutes(group, handler)
		record := httptest.NewRecorder()
		// No image: with enough permission the request fails on its input.
		engine.ServeHTTP(record, httptest.NewRequest(http.MethodPost, "/api/v8/hosts/h/docker/upgrade-execute", strings.NewReader(`{}`)))
		return record.Code
	}
	if got := call(); got != http.StatusForbidden {
		t.Fatalf("view grant: %d", got)
	}
	if _, err := db.Exec("UPDATE user_host_permissions SET level='operate'"); err != nil {
		t.Fatal(err)
	}
	if got := call(); got != http.StatusBadRequest {
		t.Fatalf("operate grant: %d", got)
	}
}
