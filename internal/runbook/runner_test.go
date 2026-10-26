package runbook

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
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
	// The legacy SQLite schema lists the sources of its time; production
	// (PostgreSQL) has no such list.
	database.Database().SetMaxOpenConns(1)
	if _, err := database.Database().Exec(`PRAGMA ignore_check_constraints = ON`); err != nil {
		t.Fatal(err)
	}
	return taskcenter.NewService(taskcenter.NewSQLiteStore(database.Database()))
}

type fakeHost struct {
	mu   sync.Mutex
	ran  []string
	fail map[string]bool
}

func (f *fakeHost) exec(_ context.Context, _ hosts.User, _, command string, _ time.Duration) (hostexec.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, command)
	if f.fail[command] {
		return hostexec.Result{Output: "boom", ExitCode: 1}, nil
	}
	return hostexec.Result{Output: "ok"}, nil
}

func waitTerminal(t *testing.T, tasks *taskcenter.Service, id string) taskcenter.Task {
	t.Helper()
	for i := 0; i < 200; i++ {
		task, err := tasks.Get(context.Background(), "u1", "admin", id)
		if err == nil && task.Terminal() {
			return task
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("task did not finish")
	return taskcenter.Task{}
}

func TestRunnerRunsStepsAndRollsBackOnFailure(t *testing.T) {
	tasks := testTasks(t)
	host := &fakeHost{fail: map[string]bool{"check-b": true}}
	runner := &Runner{Tasks: tasks, Exec: host.exec}
	steps := []Step{
		{Title: "a", Command: "do-a", Rollback: "undo-a"},
		{Title: "b", Command: "do-b", Check: "check-b", Rollback: "undo-b"},
		{Title: "c", Command: "do-c", Rollback: "undo-c"},
	}
	task, err := runner.Start(context.Background(), hosts.User{ID: "u1", Role: "admin"}, "test", "h1", steps)
	if err != nil {
		t.Fatal(err)
	}
	final := waitTerminal(t, tasks, task.ID)
	if final.Status != taskcenter.Failed || !strings.Contains(final.ErrorMessage, "已回滚 2 个步骤") {
		t.Fatalf("task=%+v", final)
	}
	if got := strings.Join(host.ran, ","); got != "do-a,do-b,check-b,undo-b,undo-a" {
		t.Fatalf("ran %s", got)
	}
	stages, _ := tasks.Stages(context.Background(), "u1", "admin", task.ID)
	if len(stages) != 3 || stages[0].Status != "success" || stages[1].Status != "failed" || stages[2].Status != "cancelled" {
		t.Fatalf("stages=%+v", stages)
	}
}

func TestRunnerSucceeds(t *testing.T) {
	tasks := testTasks(t)
	host := &fakeHost{}
	runner := &Runner{Tasks: tasks, Exec: host.exec}
	task, err := runner.Start(context.Background(), hosts.User{ID: "u1", Role: "admin"}, "test", "h1", []Step{{Command: "one", Check: "verify"}, {Command: "two"}})
	if err != nil {
		t.Fatal(err)
	}
	if final := waitTerminal(t, tasks, task.ID); final.Status != taskcenter.Success {
		t.Fatalf("task=%+v", final)
	}
	if got := strings.Join(host.ran, ","); got != "one,verify,two" {
		t.Fatalf("ran %s", got)
	}
}

func TestNormalize(t *testing.T) {
	steps, err := Normalize([]Step{{Command: "  "}, {Command: " echo hi ", TimeoutSeconds: -3}})
	if err != nil || len(steps) != 1 || steps[0].Title != "echo hi" || steps[0].TimeoutSeconds != 0 {
		t.Fatalf("steps=%+v err=%v", steps, err)
	}
	many := make([]Step, MaxSteps+1)
	for i := range many {
		many[i].Command = "x"
	}
	if _, err := Normalize(many); err == nil {
		t.Fatal("too many steps accepted")
	}
}

// The Task Center limits stage names in bytes; long Chinese titles must still
// leave every stage recorded.
func TestRunnerKeepsLongChineseTitlesWithinStageLimits(t *testing.T) {
	tasks := testTasks(t)
	host := &fakeHost{}
	runner := &Runner{Tasks: tasks, Exec: host.exec}
	title := strings.Repeat("检查磁盘空间", 30)
	task, err := runner.Start(context.Background(), hosts.User{ID: "u1", Role: "admin"}, strings.Repeat("预案", 100), "h1", []Step{{Title: title, Command: "one"}, {Title: title, Command: "two"}})
	if err != nil {
		t.Fatal(err)
	}
	if final := waitTerminal(t, tasks, task.ID); final.Status != taskcenter.Success {
		t.Fatalf("task=%+v", final)
	}
	stages, _ := tasks.Stages(context.Background(), "u1", "admin", task.ID)
	if len(stages) != 2 || stages[0].Status != "success" || stages[1].Status != "success" || len(stages[0].Name) > 128 {
		t.Fatalf("stages=%+v", stages)
	}
}
