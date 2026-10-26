package security

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func waitTask(t *testing.T, tasks *taskcenter.Service, id string) taskcenter.Task {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		task, err := tasks.Get(context.Background(), "u1", "admin", id)
		if err == nil && task.Terminal() {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("batch did not finish")
	return taskcenter.Task{}
}

func newBatchService(t *testing.T) (*Service, *taskcenter.Service) {
	t.Helper()
	ctx := context.Background()
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	db := database.Database()
	if _, err := db.Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u1','u1','admin','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	// The legacy SQLite schema lists task sources in a CHECK constraint;
	// production PostgreSQL has none. Rebuild the test table with "security".
	var schema string
	if err := db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='tasks'`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	schema = strings.Replace(schema, "'backup')", "'backup','security')", 1)
	for _, statement := range []string{`PRAGMA foreign_keys=OFF`, `PRAGMA legacy_alter_table=ON`, `ALTER TABLE tasks RENAME TO tasks_legacy`, schema, `DROP TABLE tasks_legacy`, `PRAGMA foreign_keys=ON`} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	store, err := NewStore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	tasks := taskcenter.NewService(taskcenter.NewSQLiteStore(db))
	service := NewService(store, nil)
	service.Tasks = tasks
	tasks.RegisterSourceAdapter(taskcenter.SourceSecurity, TaskAdapter{Service: service})
	return service, tasks
}

func TestBatchRunsHostsIsolatesFailuresAndRetriesOnlyFailedHosts(t *testing.T) {
	ctx := context.Background()
	service, tasks := newBatchService(t)
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "good", Name: "good", Enabled: true}, {ID: "bad", Name: "bad", Enabled: true}}
	}
	broken := true
	calls := map[string]int{}
	service.Runner = func(_ context.Context, hostID, script string, _ time.Duration) (string, int, error) {
		calls[hostID]++
		if hostID == "bad" && broken {
			return "", -1, errors.New("host unreachable")
		}
		return "lynis\t1\t3.1\nclamav\t0\t\nfail2ban\t0\t0\t0\n", 0, nil
	}
	actor := hosts.User{ID: "u1", Role: "admin"}
	if _, err := service.StartBatch(ctx, actor, "u1", "nope", "", []string{"good"}); err == nil {
		t.Fatal("unknown action accepted")
	}
	if _, err := service.StartBatch(ctx, actor, "u1", "tools", "", []string{"ghost"}); err == nil {
		t.Fatal("unknown host accepted")
	}
	task, err := service.StartBatch(ctx, actor, "u1", "tools", "", []string{"good", "bad", "good"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	if done.Status != taskcenter.Failed || !strings.Contains(done.Message, "成功 1 · 失败 1") || done.Progress != 100 {
		t.Fatalf("task=%+v", done)
	}
	stages, err := tasks.Stages(ctx, "u1", "admin", task.ID)
	if err != nil || len(stages) != 2 || stages[0].Status != "success" || stages[1].Status != "failed" || !strings.Contains(stages[1].Message, "unreachable") {
		t.Fatalf("stages=%+v err=%v", stages, err)
	}
	broken = false
	before := calls["good"]
	retried, err := tasks.Retry(ctx, "u1", "admin", task.ID)
	if err != nil {
		t.Fatal(err)
	}
	again := waitTask(t, tasks, retried.ID)
	if again.Status != taskcenter.Success || calls["good"] != before {
		t.Fatalf("retry=%+v goodCalls=%d->%d", again, before, calls["good"])
	}
}

func TestAgentUpgradeBatchGoesOnPastAHostThatFailedBeforeAnyChange(t *testing.T) {
	ctx := context.Background()
	service, tasks := newBatchService(t)
	release := AgentRelease{Version: "v1.1.0-new-r73", AgentSHA: strings.Repeat("c", 64)}
	service.AgentRelease = func() AgentRelease { return release }
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "off", Name: "off", Mode: "agent", Enabled: true}, {ID: "current", Name: "current", Mode: "agent", Enabled: true}}
	}
	service.Agent = func(_ context.Context, id string) (AgentInfo, error) {
		if id == "off" {
			return AgentInfo{AgentID: "agent-1", Version: "v1.1.0-old-r40", Status: "offline"}, nil
		}
		return AgentInfo{AgentID: "agent-2", Version: release.Version, Status: "online"}, nil
	}
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", "", []string{"off", "current"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitTask(t, tasks, task.ID)
	stages, _ := tasks.Stages(ctx, "u1", "admin", task.ID)
	if done.Status != taskcenter.Failed || len(stages) != 2 || stages[0].Status != "failed" || stages[1].Status != "success" {
		t.Fatalf("task=%+v stages=%+v", done, stages)
	}
}

func TestClipKeepsWholeCharacters(t *testing.T) {
	if got := clip("升级失败", 5); got != "升" {
		t.Fatalf("clip=%q", got)
	}
}

func TestAHostWhoseUpgradeCouldNotStartSaysWhy(t *testing.T) {
	ctx := context.Background()
	service, tasks := newBatchService(t)
	release := AgentRelease{Version: "v1.1.0-new-r73", AgentSHA: strings.Repeat("c", 64), WindowsSHA: strings.Repeat("d", 64)}
	service.AgentRelease = func() AgentRelease { return release }
	service.Hosts = func(context.Context) []HostRef {
		return []HostRef{{ID: "win", Name: "win", Mode: "agent", OS: "Windows 11", Enabled: true}}
	}
	service.Agent = func(context.Context, string) (AgentInfo, error) {
		return AgentInfo{AgentID: "agent-1", Version: "v1.1.0-old-r40", Status: "online"}, nil
	}
	service.WindowsUpgrade = func(context.Context, string, string) error { return errors.New("agent tunnel session is unavailable") }
	task, err := service.StartBatch(ctx, hosts.User{ID: "u1", Role: "admin"}, "u1", "agent-upgrade", "", []string{"win"})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(t, tasks, task.ID)
	rows, _, err := service.AgentVersions(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("rows=%+v err=%v", rows, err)
	}
	failure := rows[0].LastFailure
	if !rows[0].Upgradable || failure == nil || !failure.Unchanged || !strings.Contains(failure.Error, "tunnel") {
		t.Fatalf("row %+v failure %+v", rows[0], failure)
	}
}
