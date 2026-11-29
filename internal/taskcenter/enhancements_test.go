package taskcenter

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newTestSQLiteService(t *testing.T) *Service {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	schema := `
CREATE TABLE tasks (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	source TEXT NOT NULL,
	source_id TEXT NOT NULL DEFAULT '',
	host_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	status TEXT NOT NULL,
	progress INTEGER NOT NULL DEFAULT 0,
	attempt INTEGER NOT NULL DEFAULT 1,
	retry_of TEXT NOT NULL DEFAULT '',
	cancel_requested INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL DEFAULT '',
	error_message TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	started_at TEXT,
	finished_at TEXT
);
CREATE TABLE task_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id TEXT NOT NULL,
	sequence INTEGER NOT NULL,
	stream TEXT NOT NULL,
	message TEXT NOT NULL,
	created_at TEXT NOT NULL,
	UNIQUE(task_id, sequence)
);
CREATE TABLE task_stages (
	task_id TEXT NOT NULL,
	sequence INTEGER NOT NULL,
	name TEXT NOT NULL,
	status TEXT NOT NULL,
	progress INTEGER NOT NULL DEFAULT 0,
	message TEXT NOT NULL DEFAULT '',
	started_at TEXT,
	finished_at TEXT,
	PRIMARY KEY(task_id, sequence)
);`
	if _, err := db.Exec(schema); err != nil {
		t.Fatal(err)
	}
	return NewService(NewSQLiteStore(db))
}

func TestNonAdminSeesOwnHostLessTasks(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()
	svc.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) {
		return []string{"host-1"}, nil
	}
	t1, err := svc.Create(ctx, Task{UserID: "u1", Source: SourceK8s, HostID: "", Name: "cluster upgrade"})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := svc.Create(ctx, Task{UserID: "u1", Source: SourceSoftware, HostID: "host-1", Name: "install nginx"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.Create(ctx, Task{UserID: "u1", Source: SourceSoftware, HostID: "host-2", Name: "hidden host"})
	if err != nil {
		t.Fatal(err)
	}
	items, total, err := svc.List(ctx, "u1", "member", Filter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 || len(items) != 2 {
		t.Fatalf("expected 2 tasks (host-less + host-1), got total=%d len=%d", total, len(items))
	}
	ids := map[string]bool{items[0].ID: true, items[1].ID: true}
	if !ids[t1.ID] || !ids[t2.ID] {
		t.Fatalf("missing expected tasks: got %v", ids)
	}

	// Also verify user with zero host grants still sees their host-less tasks.
	svc.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) {
		return []string{}, nil
	}
	items, total, err = svc.List(ctx, "u1", "member", Filter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(items) != 1 || items[0].ID != t1.ID {
		t.Fatalf("expected only host-less task %s, got total=%d items=%v", t1.ID, total, items)
	}
}

func TestListSearchTimeRangeActiveOnlyAndSummary(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()
	base := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	now := base
	svc.Now = func() time.Time { return now }

	t1, _ := svc.Create(ctx, Task{UserID: "admin", Source: SourceBackup, HostID: "h1", Name: "nightly mysql backup"})
	_, _ = svc.Transition(ctx, "admin", "admin", t1.ID, Running, "running")
	now = base.Add(10 * time.Second)
	_, _ = svc.Transition(ctx, "admin", "admin", t1.ID, Success, "done")

	now = base.Add(1 * time.Hour)
	t2, _ := svc.Create(ctx, Task{UserID: "admin", Source: SourceDocker, HostID: "h2", Name: "pull redis image"})
	_, _ = svc.Transition(ctx, "admin", "admin", t2.ID, Running, "pulling")
	now = base.Add(1*time.Hour + 30*time.Second)
	_, _ = svc.Transition(ctx, "admin", "admin", t2.ID, Failed, "timeout pulling")

	now = base.Add(2 * time.Hour)
	t3, _ := svc.Create(ctx, Task{UserID: "admin", Source: SourceSoftware, HostID: "h1", Name: "install caddy"})
	_, _ = svc.Transition(ctx, "admin", "admin", t3.ID, Running, "installing")

	// Search by query
	found, total, err := svc.List(ctx, "admin", "admin", Filter{Query: "redis"})
	if err != nil || total != 1 || found[0].ID != t2.ID {
		t.Fatalf("query search failed: total=%d err=%v", total, err)
	}
	// ActiveOnly
	active, total, err := svc.List(ctx, "admin", "admin", Filter{ActiveOnly: true})
	if err != nil || total != 1 || active[0].ID != t3.ID {
		t.Fatalf("activeOnly failed: total=%d err=%v", total, err)
	}
	// Time range Since
	recent, total, err := svc.List(ctx, "admin", "admin", Filter{Since: base.Add(90 * time.Minute)})
	if err != nil || total != 1 || recent[0].ID != t3.ID {
		t.Fatalf("since filter failed: total=%d err=%v", total, err)
	}

	// Summary KPIs
	summary, err := svc.Summary(ctx, "admin", "admin", Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Total != 3 || summary.Active != 1 || summary.Running != 1 || summary.Success != 1 || summary.Failed != 1 {
		t.Fatalf("unexpected summary counts: %+v", summary)
	}
	if summary.SuccessRate != 50 {
		t.Fatalf("expected 50%% success rate, got %v", summary.SuccessRate)
	}
	if summary.AvgDurationMs != 20000 {
		t.Fatalf("expected 20000ms avg duration, got %d", summary.AvgDurationMs)
	}
	// Durations cover the last week only.
	now = base.AddDate(0, 0, 8)
	if later, laterErr := svc.Summary(ctx, "admin", "admin", Filter{}); laterErr != nil || later.AvgDurationMs != 0 || later.Total != 3 {
		t.Fatalf("durations of old tasks counted: %+v %v", later, laterErr)
	}
	if len(summary.TopFailingSources) != 1 || summary.TopFailingSources[0].Key != string(SourceDocker) {
		t.Fatalf("unexpected top failing sources: %+v", summary.TopFailingSources)
	}
}

func TestPauseResumeDeleteAndWatchdog(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return now }

	task, err := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "op1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Transition(ctx, "u1", "member", task.ID, Running, "running"); err != nil {
		t.Fatal(err)
	}
	// Cannot delete active task
	if err := svc.Delete(ctx, "u1", "member", task.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected ErrInvalidTransition deleting active task, got %v", err)
	}
	// Pause -> Resume
	paused, err := svc.Pause(ctx, "u1", "member", task.ID)
	if err != nil || paused.Status != Paused {
		t.Fatalf("pause failed: task=%+v err=%v", paused, err)
	}
	resumed, err := svc.Resume(ctx, "u1", "member", task.ID)
	if err != nil || resumed.Status != Running {
		t.Fatalf("resume failed: task=%+v err=%v", resumed, err)
	}

	// Watchdog marks stale abandoned running task as interrupted
	now = now.Add(3 * time.Hour)
	healed, err := svc.CheckStaleTasks(ctx, 2*time.Hour)
	if err != nil || healed != 1 {
		t.Fatalf("expected 1 healed task, got healed=%d err=%v", healed, err)
	}
	after, _ := svc.Get(ctx, "u1", "member", task.ID)
	if after.Status != Interrupted {
		t.Fatalf("expected interrupted after watchdog, got %s", after.Status)
	}

	// Now terminal task can be deleted
	if err := svc.Delete(ctx, "u1", "member", task.ID); err != nil {
		t.Fatalf("delete terminal task failed: %v", err)
	}
	if _, err := svc.Get(ctx, "u1", "member", task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestRedactPreservesErrorsAndMasksSecrets(t *testing.T) {
	// Diagnostic error lines without secret values must remain readable
	for _, msg := range []string{
		"ssh: permission denied (publickey,password)",
		"FATAL: password authentication failed for user root",
		"token expired, please sign in again",
	} {
		if got := redact(msg); got != msg {
			t.Fatalf("redact mangled diagnostic error %q -> %q", msg, got)
		}
	}
	// Secret values must be masked
	if got := redact("curl -H 'Authorization: Bearer supersecret123' https://u:p@example.com"); strings.Contains(got, "supersecret123") || strings.Contains(got, ":p@") {
		t.Fatalf("redact leaked secret: %q", got)
	}
	if got := redact("API_KEY=hidden"); got != "[REDACTED]" {
		t.Fatalf("expected exact [REDACTED] for pure secret assignment, got %q", got)
	}
}

func TestRunRecoversFromWorkerPanic(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()
	task, err := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "panic-op"})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Run(ctx, task, func(context.Context) error {
		panic("boom")
	}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, err := svc.Get(ctx, "u1", "member", task.ID)
		if err == nil && got.Status == Failed {
			if !strings.Contains(got.Message, "boom") {
				t.Fatalf("expected panic reason in message, got %q", got.Message)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("timed out waiting for panicked worker to mark task failed")
}

func TestConcurrencyLimitAndPriorityQueue(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()
	svc.SetConcurrencyPolicy(ConcurrencyPolicy{MaxGlobal: 1, MaxPerHost: 1})

	gate := make(chan struct{})
	order := make(chan string, 3)

	t1, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, HostID: "h1", Name: "first", Priority: 0})
	tLow, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, HostID: "h1", Name: "low", Priority: -10})
	tHigh, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, HostID: "h1", Name: "high", Priority: 20})

	started1 := make(chan struct{})
	if err := svc.Run(ctx, t1, func(context.Context) error {
		close(started1)
		<-gate
		order <- "first"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	<-started1

	_ = svc.Run(ctx, tLow, func(context.Context) error {
		order <- "low"
		return nil
	})
	_ = svc.Run(ctx, tHigh, func(context.Context) error {
		order <- "high"
		return nil
	})

	// Wait until both tLow and tHigh are queued in the scheduler.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if svc.GetConcurrencyStats().WaitingCount == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(gate)

	got := []string{<-order, <-order, <-order}
	if got[0] != "first" || got[1] != "high" || got[2] != "low" {
		t.Fatalf("expected priority order [first high low], got %v", got)
	}
}

func TestDependsOnChainingAndFailureAutoCancel(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()

	// Case 1: prerequisite succeeds -> dependent runs and succeeds
	parent, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "parent"})
	child, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "child", DependsOn: parent.ID})
	ranChild := make(chan bool, 1)
	_ = svc.Run(ctx, child, func(context.Context) error {
		ranChild <- true
		return nil
	})
	_, _ = svc.Transition(ctx, "u1", "member", parent.ID, Running, "running")
	_, _ = svc.Transition(ctx, "u1", "member", parent.ID, Success, "done")
	select {
	case <-ranChild:
	case <-time.After(2 * time.Second):
		t.Fatal("dependent child task did not run after parent succeeded")
	}

	// Case 2: prerequisite fails -> dependent auto-cancels
	parentFail, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "parent-fail"})
	childCancel, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "child-cancel", DependsOn: parentFail.ID})
	_ = svc.Run(ctx, childCancel, func(context.Context) error {
		t.Error("dependent child should not run when parent failed")
		return nil
	})
	_, _ = svc.Transition(ctx, "u1", "member", parentFail.ID, Running, "running")
	_, _ = svc.Transition(ctx, "u1", "member", parentFail.ID, Failed, "boom")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		got, err := svc.Get(ctx, "u1", "member", childCancel.ID)
		if err == nil && got.Status == Cancelled {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("dependent child was not auto-cancelled after parent failed")
}

func TestUpdateScheduleValidationAndPersistence(t *testing.T) {
	svc := newTestSQLiteService(t)
	ctx := context.Background()
	parent, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "p"})
	task, _ := svc.Create(ctx, Task{UserID: "u1", Source: SourceOperations, Name: "t"})
	prio := 15
	timeout := 120
	runAfter := time.Now().UTC().Add(5 * time.Minute).Truncate(time.Second)
	updated, err := svc.UpdateSchedule(ctx, "u1", "member", task.ID, ScheduleUpdate{
		Priority:       &prio,
		DependsOn:      &parent.ID,
		TimeoutSeconds: &timeout,
		RunAfter:       &runAfter,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Priority != 15 || updated.DependsOn != parent.ID || updated.TimeoutSeconds != 120 || updated.RunAfter.IsZero() {
		t.Fatalf("unexpected updated schedule: %+v", updated)
	}
	// Self-dependency must be rejected
	if _, err := svc.UpdateSchedule(ctx, "u1", "member", task.ID, ScheduleUpdate{DependsOn: &task.ID}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("expected ErrInvalidTask on self dependency, got %v", err)
	}
}
