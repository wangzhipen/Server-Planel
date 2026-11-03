package api

import (
	"context"
	"encoding/json"
	"github.com/dapenginfo/server-panel-v4/internal/auth"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/transfer"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestTransferRequiresDestinationOperateAtCreateAndStart(t *testing.T) {
	ctx := context.Background()
	db, err := migration.Open(filepath.Join(t.TempDir(), "review.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = auth.NewSQLiteStore(db.Database()).CreateUser(ctx, auth.User{ID: "u1", Username: "review", Role: "user", Password: "fixture", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	manager := hosts.NewService(hosts.NewSQLiteRepository(db.Database()).(hosts.Store))
	a, err := manager.Create(ctx, hosts.Host{ID: "host-a", Name: "source", Address: "192.0.2.1", OS: "linux", ConnectionMode: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := manager.Create(ctx, hosts.Host{ID: "host-b", Name: "destination", Address: "192.0.2.2", OS: "linux", ConnectionMode: "agent"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Database().Exec("CREATE TABLE IF NOT EXISTS user_host_permissions (user_id TEXT,host_id TEXT,level TEXT,expires_at TEXT,created_at TEXT)")
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"level", "expires_at"} {
		if _, e := db.Database().Exec("SELECT " + column + " FROM user_host_permissions LIMIT 1"); e != nil {
			if _, e = db.Database().Exec("ALTER TABLE user_host_permissions ADD COLUMN " + column + " TEXT"); e != nil {
				t.Fatal(e)
			}
		}
	}
	for _, id := range []string{a.ID, b.ID} {
		if _, err = db.Database().Exec("INSERT INTO user_host_permissions (user_id,host_id,level,created_at) VALUES (?,?,?,?)", "u1", id, "view", "2026-11-04T00:00:00Z"); err != nil {
			t.Fatal(err)
		}
	}
	access := hosts.NewSQLiteAccessResolver(db.Database())
	level, err := access.HostLevel(hosts.User{ID: "u1", Role: "user"}, b.ID)
	if err != nil || level != hosts.LevelView {
		t.Fatalf("fixture: level=%v err=%v", level, err)
	}
	h := NewWorkflowHandler(nil, transfer.New(nil), nil, nil, access, nil, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: "user"})
		c.Next()
	})
	RegisterWorkflowRoutes(router.Group("/api/v8"), h)
	body, _ := json.Marshal(map[string]any{"sourceType": "host", "sourceHostId": a.ID, "sourcePath": "/allowed/source", "destinationType": "host", "destinationHostId": b.ID, "destinationPath": "/allowed/destination", "size": 1})
	record := httptest.NewRecorder()
	request := httptest.NewRequest("POST", "/api/v8/transfers", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(record, request)

	if record.Code != 403 {
		t.Fatalf("view destination create=%d: %s", record.Code, record.Body.String())
	}
	if _, err = db.Database().Exec("UPDATE user_host_permissions SET level='operate' WHERE host_id=?", b.ID); err != nil {
		t.Fatal(err)
	}
	allowed := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/api/v8/transfers", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(allowed, req)
	if allowed.Code != 201 {
		t.Fatalf("allowed create: %d %s", allowed.Code, allowed.Body.String())
	}
	var response struct {
		Task transfer.Task `json:"task"`
	}
	if err = json.Unmarshal(allowed.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Database().Exec("UPDATE user_host_permissions SET level='view' WHERE host_id=?", b.ID); err != nil {
		t.Fatal(err)
	}
	start := httptest.NewRecorder()
	router.ServeHTTP(start, httptest.NewRequest("POST", "/api/v8/transfers/"+response.Task.ID+"/start", nil))
	if start.Code != 403 {
		t.Fatalf("revoked start: %d %s", start.Code, start.Body.String())
	}
}
