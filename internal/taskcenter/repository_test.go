package taskcenter

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestSQLiteStorePersistsTaskAndLogs(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u1','u1','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewSQLiteStore(database.Database()))
	service.AccessibleHostIDs = func(context.Context, string, string) ([]string, error) { return []string{"h1"}, nil }
	item, err := service.Create(context.Background(), Task{UserID: "u1", Source: SourceBatch, HostID: "h1", Name: "health sweep"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "u1", "member", item.ID, Running, "started"); err != nil {
		t.Fatal(err)
	}
	if err := service.AddLog(context.Background(), "u1", "member", item.ID, "stdout", "ok"); err != nil {
		t.Fatal(err)
	}
	read, err := service.Get(context.Background(), "u1", "member", item.ID)
	if err != nil || read.Status != Running {
		t.Fatalf("read=%+v err=%v", read, err)
	}
	logs, err := service.Logs(context.Background(), "u1", "member", item.ID, 0, 10)
	if err != nil || len(logs) != 1 || logs[0].Message != "ok" {
		t.Fatalf("logs=%+v err=%v", logs, err)
	}
	updated, err := NewSQLiteStore(database.Database()).UpdateRetry(context.Background(), item.ID, "previous-task", 2)
	if err != nil || updated.RetryOf != "previous-task" || updated.Attempt != 2 {
		t.Fatalf("retry metadata=%+v err=%v", updated, err)
	}
	if _, err := service.Create(context.Background(), Task{UserID: "u1", Source: SourceBatch, HostID: "h2", Name: "unauthorized"}); err != nil {
		t.Fatal(err)
	}
	visible, total, err := service.List(context.Background(), "u1", "member", Filter{})
	if err != nil || total != 1 || len(visible) != 1 || visible[0].HostID != "h1" {
		t.Fatalf("authorized task filter visible=%+v total=%d err=%v", visible, total, err)
	}
}

func TestSQLiteStorePersistsBoundedTaskStages(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "stages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u-stage','stage','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteStore(database.Database())
	service := NewService(store)
	task, err := service.Create(context.Background(), Task{UserID: "u-stage", Source: SourceSoftware, Name: "install"})
	if err != nil {
		t.Fatal(err)
	}
	started, err := service.SetStage(context.Background(), "u-stage", "member", Stage{TaskID: task.ID, Sequence: 0, Name: "download", Status: "running", Progress: 25, Message: "fetching"})
	if err != nil || started.StartedAt.IsZero() || started.Status != "running" {
		t.Fatalf("started stage=%+v err=%v", started, err)
	}
	finished, err := service.SetStage(context.Background(), "u-stage", "member", Stage{TaskID: task.ID, Sequence: 0, Name: "download", Status: "success", Progress: 100, Message: "done"})
	if err != nil || finished.StartedAt.IsZero() || finished.FinishedAt.IsZero() || finished.Progress != 100 {
		t.Fatalf("finished stage=%+v err=%v", finished, err)
	}
	items, err := service.Stages(context.Background(), "u-stage", "member", task.ID)
	if err != nil || len(items) != 1 || items[0].Status != "success" {
		t.Fatalf("stages=%+v err=%v", items, err)
	}
	if _, err := service.SetStage(context.Background(), "u-stage", "member", Stage{TaskID: task.ID, Sequence: 0, Name: "download", Status: "unknown", Progress: 1}); !errors.Is(err, ErrInvalidTask) {
		t.Fatalf("invalid stage status err=%v", err)
	}
}

func TestRetentionDryRunAndPruneNeverTouchesRunning(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "retention.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u-ret','ret','admin','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteStore(database.Database())
	old := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, item := range []Task{
		{ID: "done-old", UserID: "u-ret", Source: SourceBatch, Name: "old", Status: Success, Attempt: 1, CreatedAt: old, UpdatedAt: old},
		{ID: "running-old", UserID: "u-ret", Source: SourceBatch, Name: "running", Status: Running, Attempt: 1, CreatedAt: old, UpdatedAt: old},
	} {
		if _, err := store.Create(context.Background(), item); err != nil {
			t.Fatal(err)
		}
	}
	service := NewService(store)
	preview, err := service.Prune(context.Background(), RetentionPolicy{KeepFor: 24 * time.Hour, DryRun: true})
	if err != nil || preview.Candidates != 1 || preview.Deleted != 0 {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	result, err := service.Prune(context.Background(), RetentionPolicy{KeepFor: 24 * time.Hour, BatchSize: 10})
	if err != nil || result.Deleted != 1 {
		t.Fatalf("prune=%+v err=%v", result, err)
	}
	if _, err := store.Get(context.Background(), "running-old"); err != nil {
		t.Fatalf("running task removed: %v", err)
	}
}

func TestRetryIsIdempotentAcrossReconnect(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "retry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u-retry','retry','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteStore(database.Database())
	service := NewService(store)
	parent, err := service.Create(context.Background(), Task{UserID: "u-retry", Source: SourceBatch, Name: "retryable"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "u-retry", "member", parent.ID, Failed, "failed"); err != nil {
		t.Fatal(err)
	}
	first, err := service.Retry(context.Background(), "u-retry", "member", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Retry(context.Background(), "u-retry", "member", parent.ID)
	if err != nil || second.ID != first.ID {
		t.Fatalf("same-process retry = first=%+v second=%+v err=%v", first, second, err)
	}
	// A fresh service has no in-memory cache; the repository lookup must still
	// return the original child instead of creating a duplicate task.
	reconnected, err := NewService(NewSQLiteStore(database.Database())).Retry(context.Background(), "u-retry", "member", parent.ID)
	if err != nil || reconnected.ID != first.ID {
		t.Fatalf("reconnected retry = %+v err=%v first=%s", reconnected, err, first.ID)
	}
	var count int
	if err := database.Database().QueryRow(`SELECT COUNT(*) FROM tasks WHERE retry_of=?`, parent.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("retry children=%d, want 1", count)
	}
}

func TestRetryIsIdempotentWhenLegacyDuplicatesDisableIndex(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "legacy-retry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u-legacy','legacy','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	if _, err := database.Database().Exec(`DROP INDEX IF EXISTS tasks_retry_parent`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"legacy-child-a", "legacy-child-b"} {
		if _, err := database.Database().Exec(`INSERT INTO tasks (id,user_id,source,name,status,attempt,retry_of,created_at,updated_at) VALUES (?,?,'batch','legacy', 'queued',1,'legacy-parent','2025-01-01','2025-01-01')`, id, "u-legacy"); err != nil {
			t.Fatal(err)
		}
	}
	store := NewSQLiteStore(database.Database())
	service := NewService(store)
	parent, err := service.Create(context.Background(), Task{UserID: "u-legacy", Source: SourceBatch, Name: "new retryable"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Transition(context.Background(), "u-legacy", "member", parent.ID, Failed, "failed"); err != nil {
		t.Fatal(err)
	}
	services := []*Service{NewService(NewSQLiteStore(database.Database())), NewService(NewSQLiteStore(database.Database()))}
	results := make([]Task, len(services))
	errs := make([]error, len(services))
	var wait sync.WaitGroup
	for index, item := range services {
		wait.Add(1)
		go func(index int, item *Service) {
			defer wait.Done()
			results[index], errs[index] = item.Retry(context.Background(), "u-legacy", "member", parent.ID)
		}(index, item)
	}
	wait.Wait()
	if errs[0] != nil || errs[1] != nil || results[0].ID == "" || results[0].ID != results[1].ID {
		t.Fatalf("concurrent retry results=%+v errors=%v", results, errs)
	}
	var count int
	if err := database.Database().QueryRow(`SELECT COUNT(*) FROM tasks WHERE retry_of=?`, parent.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("new-parent retry children=%d, want 1", count)
	}
}

// A finished task mirrored again (software tasks are, on every start) keeps
// its finish time; r411's restart had made a week of old tasks look just
// finished in the task tray (2026-11 inspection).
func TestSyncMirrorKeepsAFinishedTaskAsItWas(t *testing.T) {
	database, err := migration.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err := database.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('u1','u1','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewSQLiteStore(database.Database()))
	clock := time.Date(2026, 11, 18, 19, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return clock }
	item := Task{ID: "software-1", UserID: "u1", Source: SourceSoftware, SourceID: "software-1", Name: "install docker", Status: Success, Progress: 100, Message: "installed"}
	finishedAt := func() string {
		var value sql.NullString
		if err := database.Database().QueryRow(`SELECT finished_at FROM tasks WHERE id='software-1'`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value.String
	}
	first, err := service.SyncMirror(context.Background(), item)
	stamp := finishedAt()
	if err != nil || first.Status != Success || stamp == "" {
		t.Fatalf("first mirror = %+v, %q, %v", first, stamp, err)
	}
	clock = clock.Add(48 * time.Hour)
	again, err := service.SyncMirror(context.Background(), item)
	if err != nil {
		t.Fatal(err)
	}
	if finishedAt() != stamp || !again.UpdatedAt.Equal(first.UpdatedAt) {
		t.Fatalf("finished task moved: %q -> %q, updated %v -> %v", stamp, finishedAt(), first.UpdatedAt, again.UpdatedAt)
	}
	item.Message = "installed (corrected)"
	changed, err := service.SyncMirror(context.Background(), item)
	if err != nil || changed.Message != "installed (corrected)" || finishedAt() != stamp {
		t.Fatalf("message update = %+v, %v", changed, err)
	}
}
