package web

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func TestK8sTaskMirrorFollowsTheTask(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u1','u1','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	// The legacy SQLite schema lists the sources of its time; production
	// (PostgreSQL) has no such list.
	database.Database().SetMaxOpenConns(1)
	if _, err := database.Database().Exec(`PRAGMA ignore_check_constraints = ON`); err != nil {
		t.Fatal(err)
	}
	tasks := taskcenter.NewService(taskcenter.NewSQLiteStore(database.Database()))
	mirror := &k8sTaskMirror{tasks: tasks, pending: map[string]k8s.Task{}, logged: map[string]int{}}
	ctx := context.Background()
	task := k8s.Task{ID: "t1", UserID: "u1", Title: "迁移存储", State: "running", Steps: []string{"a", "b", "c", "d"}, Step: 1, Log: []string{"10:00:00 开始"}}
	item, err := mirror.sync(ctx, task)
	if err != nil || item.Status != taskcenter.Running || item.Progress != 25 || item.Source != taskcenter.SourceK8s {
		t.Fatalf("item=%+v err=%v", item, err)
	}
	task.Step, task.Log = 3, append(task.Log, "10:00:05 第二步", "10:00:09 第三步")
	if _, err := mirror.sync(ctx, task); err != nil {
		t.Fatal(err)
	}
	logs, _ := tasks.Logs(ctx, "u1", "admin", "t1", 0, 10)
	if len(logs) != 3 || logs[2].Message != "第三步" {
		t.Fatalf("logs=%+v", logs)
	}
	// A cancelled run ends cancelled even when "cancelling" was never seen.
	task.State = "cancelled"
	item, err = mirror.sync(ctx, task)
	if err != nil || item.Status != taskcenter.Cancelled {
		t.Fatalf("item=%+v err=%v", item, err)
	}
	// A resumed run is a new entry.
	task.State, task.Mirror = "running", "t1-run2"
	item, err = mirror.sync(ctx, task)
	if err != nil || item.ID != "t1-run2" || item.Status != taskcenter.Running {
		t.Fatalf("item=%+v err=%v", item, err)
	}
	task.State, task.Step = "succeeded", 4
	if item, _ = mirror.sync(ctx, task); item.Status != taskcenter.Success || item.Progress != 100 {
		t.Fatalf("item=%+v", item)
	}
}
