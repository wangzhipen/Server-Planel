package api

import (
	"context"
	"fmt"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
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

func TestWorkflowDockerTaskResponsesHideExecutionSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := migration.Open(filepath.Join(t.TempDir(), "task-private.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('private-admin','private-admin','admin','salt','hash',1,'2026-10-01','2026-10-01')`); err != nil {
		t.Fatal(err)
	}
	tasks := taskcenter.NewService(taskcenter.NewSQLiteStore(db.Database()))
	raw := taskcenter.EncodeDockerSourceWithMode("fixture-host", "ssh", protocol.DockerRequest{Action: "project_save", ProjectName: "private-project", ComposeContent: "POSTGRES_PASSWORD: response-secret-sentinel", ProjectFiles: map[string]string{"init.sql": "private-sql-sentinel"}})
	queued, err := tasks.Create(context.Background(), taskcenter.Task{UserID: "private-admin", HostID: "fixture-host", Source: taskcenter.SourceDocker, SourceID: raw, Name: "private project"})
	if err != nil {
		t.Fatal(err)
	}
	failed, err := tasks.Create(context.Background(), taskcenter.Task{UserID: "private-admin", HostID: "fixture-host", Source: taskcenter.SourceDocker, SourceID: raw, Name: "private retry"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Transition(context.Background(), "private-admin", "admin", failed.ID, taskcenter.Running, ""); err != nil {
		t.Fatal(err)
	}
	if _, err = tasks.Transition(context.Background(), "private-admin", "admin", failed.ID, taskcenter.Failed, ""); err != nil {
		t.Fatal(err)
	}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "fixture-host", Enabled: true}), nil)
	h := NewWorkflowHandler(tasks, nil, nil, nil, access, nil, nil)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "private-admin", Role: "admin"})
		c.Next()
	})
	router.GET("/tasks", h.ListTasks)
	router.GET("/tasks/:taskId", h.GetTask)
	router.POST("/tasks/:taskId/cancel", h.CancelTask)
	router.POST("/tasks/:taskId/retry", h.RetryTask)
	for _, request := range []struct{ method, path string }{{"GET", "/tasks"}, {"GET", "/tasks/" + queued.ID}, {"POST", "/tasks/" + queued.ID + "/cancel"}, {"POST", "/tasks/" + failed.ID + "/retry"}} {
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(request.method, request.path, nil))
		if response.Code != 200 {
			t.Fatalf("task response route failed HTTP%d", response.Code)
		}
		body := response.Body.String()
		if strings.Contains(body, "response-secret-sentinel") || strings.Contains(body, "private-sql-sentinel") || strings.Contains(body, "composeContent") {
			t.Fatal("task API exposed durable execution inputs")
		}
	}
	persisted, err := tasks.Store.Get(context.Background(), failed.ID)
	if err != nil || persisted.SourceID != raw {
		t.Fatal("safe projection changed durable retry inputs")
	}
}
