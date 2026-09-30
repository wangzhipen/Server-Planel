package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/gin-gonic/gin"
)

func TestWorkflowTaskHistoryReadableByAdminAfterHostRemoval(t *testing.T) {
	gin.SetMode(gin.TestMode)
	database, err := migration.Open(filepath.Join(t.TempDir(), "task-history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	for _, user := range []struct{ id, name, role string }{
		{"admin-1", "admin", "admin"},
		{"member-1", "member", "member"},
	} {
		if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES (?,?,?,?,?,1,'2026-09-28','2026-09-28')`, user.id, user.name, user.role, "salt", "hash"); err != nil {
			t.Fatal(err)
		}
	}
	service := taskcenter.NewService(taskcenter.NewSQLiteStore(database.Database()))
	ctx := context.Background()
	adminTask, err := service.Create(ctx, taskcenter.Task{UserID: "admin-1", HostID: "removed-host", Source: taskcenter.SourceBatch, Name: "delete acceptance VM"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(ctx, "admin-1", "admin", adminTask.ID, taskcenter.Running, "deleting"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(ctx, "admin-1", "admin", adminTask.ID, taskcenter.Failed, "shutdown was not confirmed"); err != nil {
		t.Fatal(err)
	}
	if err := service.AddLog(ctx, "admin-1", "admin", adminTask.ID, "stderr", "shutdown was not confirmed; resources retained"); err != nil {
		t.Fatal(err)
	}
	memberTask, err := service.Create(ctx, taskcenter.Task{UserID: "member-1", HostID: "removed-host", Source: taskcenter.SourceBatch, Name: "member task"})
	if err != nil {
		t.Fatal(err)
	}

	hostAccess := hosts.NewAccessResolver(hosts.NewMemoryRepository(), nil) // the referenced Host has been deleted
	makeRouter := func(id, role string) *gin.Engine {
		engine := gin.New()
		engine.Use(func(c *gin.Context) {
			c.Set("server.panel.principal", server.Principal{ID: id, Role: role})
			c.Next()
		})
		group := engine.Group("/api/v8")
		group.GET("/tasks/:taskId", NewWorkflowHandler(service, nil, nil, nil, hostAccess, nil, nil).GetTask)
		group.GET("/tasks/:taskId/logs", NewWorkflowHandler(service, nil, nil, nil, hostAccess, nil, nil).GetTaskLogs)
		return engine
	}
	adminRouter := makeRouter("admin-1", "admin")
	for _, path := range []string{fmt.Sprintf("/api/v8/tasks/%s", adminTask.ID), fmt.Sprintf("/api/v8/tasks/%s/logs", adminTask.ID)} {
		record := httptest.NewRecorder()
		adminRouter.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusOK {
			t.Fatalf("administrator could not read durable task history at %s: %d %s", path, record.Code, record.Body.String())
		}
	}
	memberRouter := makeRouter("member-1", "member")
	for _, path := range []string{fmt.Sprintf("/api/v8/tasks/%s", memberTask.ID), fmt.Sprintf("/api/v8/tasks/%s/logs", memberTask.ID)} {
		record := httptest.NewRecorder()
		memberRouter.ServeHTTP(record, httptest.NewRequest(http.MethodGet, path, nil))
		if record.Code != http.StatusForbidden {
			t.Fatalf("member read task history for a removed/inaccessible Host at %s: %d %s", path, record.Code, record.Body.String())
		}
	}
}
