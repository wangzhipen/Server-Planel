package batchexec

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func testTasks(t *testing.T) *taskcenter.Service {
	t.Helper()
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u1','u1','admin','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	database.Database().SetMaxOpenConns(1)
	if _, err := database.Database().Exec(`PRAGMA ignore_check_constraints = ON`); err != nil {
		t.Fatal(err)
	}
	return taskcenter.NewService(taskcenter.NewSQLiteStore(database.Database()))
}

func waitTask(t *testing.T, tasks *taskcenter.Service, id string) taskcenter.Task {
	t.Helper()
	for i := 0; i < 300; i++ {
		task, err := tasks.Get(context.Background(), "u1", "admin", id)
		if err == nil && task.Terminal() {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task did not finish")
	return taskcenter.Task{}
}

func TestBatchIsATaskWithAStagePerHost(t *testing.T) {
	tasks := testTasks(t)
	service := &Service{
		Tasks: tasks,
		Hosts: fakeHosts{{ID: "a", Name: "web01", Enabled: true}, {ID: "b", Name: "web02", Enabled: true}},
		Exec: func(_ context.Context, _ hosts.User, hostID, _ string, _ time.Duration) (hostexec.Result, error) {
			if hostID == "b" {
				return hostexec.Result{Output: "boom", ExitCode: 1}, nil
			}
			return hostexec.Result{Output: "fine"}, nil
		},
	}
	service.Register()
	user := hosts.User{ID: "u1", Role: "admin"}
	batch, err := service.Start(user, []string{"a", "b"}, "uptime", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	task := waitTask(t, tasks, batch.ID)
	if task.Source != taskcenter.SourceBatch || task.Status != taskcenter.Failed {
		t.Fatalf("task %+v", task)
	}
	stages, _ := tasks.Stages(context.Background(), "u1", "admin", batch.ID)
	if len(stages) != 2 || stages[0].Name != "web01" || stages[0].Status != "success" || stages[1].Status != "failed" {
		t.Fatalf("stages %+v", stages)
	}
	// After a restart only the task remains.
	fresh := &Service{Tasks: tasks}
	again, err := fresh.Get(user, batch.ID)
	if err != nil || !again.Done || len(again.Results) != 2 || again.Results[1].State != "failed" {
		t.Fatalf("from the task: %+v %v", again, err)
	}
}

func TestBatchCancelStopsRemainingHosts(t *testing.T) {
	tasks := testTasks(t)
	started := make(chan struct{}, 20)
	many := fakeHosts{}
	ids := []string{}
	for _, id := range []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"} {
		many = append(many, hosts.Host{ID: id, Name: "h" + id, Enabled: true})
		ids = append(ids, id)
	}
	service := &Service{
		Tasks: tasks,
		Hosts: many,
		Exec: func(ctx context.Context, _ hosts.User, _, _ string, _ time.Duration) (hostexec.Result, error) {
			started <- struct{}{}
			<-ctx.Done()
			return hostexec.Result{ExitCode: -1}, ctx.Err()
		},
	}
	service.Register()
	batch, err := service.Start(hosts.User{ID: "u1", Role: "admin"}, ids, "sleep 100", 10, false)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := tasks.Cancel(context.Background(), "u1", "admin", batch.ID); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	task := waitTask(t, tasks, batch.ID)
	if task.Status != taskcenter.Cancelled {
		t.Fatalf("task %+v", task)
	}
	stages, _ := tasks.Stages(context.Background(), "u1", "admin", batch.ID)
	for _, stage := range stages {
		if stage.Status != "cancelled" {
			t.Fatalf("stage %+v", stage)
		}
	}
}
