package transfer

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

type testAuth struct{ err error }

func (a testAuth) AuthorizeTransfer(context.Context, string, string, string) error { return a.err }
func TestServiceAuthorizesBothHostsAndProtectsTerminalState(t *testing.T) {
	s := New(testAuth{})
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b"})
	if err != nil {
		t.Fatal(err)
	}
	if task.Status != Queued || task.ID == "" {
		t.Fatalf("task=%#v", task)
	}
	updated, err := s.Update(task.ID, Success, 10, "sum")
	if err != nil || updated.Status != Success {
		t.Fatalf("updated=%#v err=%v", updated, err)
	}
	unchanged, err := s.Update(task.ID, Running, 0, "")
	if err != nil || unchanged.Status != Success {
		t.Fatalf("terminal changed: %#v", unchanged)
	}
	if _, err := New(testAuth{err: errors.New("denied")}).Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b"}); err == nil {
		t.Fatal("unauthorized transfer accepted")
	}
}

func TestServicePersistsOneAuthoritativeTaskCenterLifecycle(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "transfer-task-center.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = migrations.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "u", "u", "admin", "salt", "hash", 1, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Database().Exec(`INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, "a", "a", "192.0.2.1", 22, 3389, "linux", "test", "agent", "agent", nil, 1, now, now); err != nil {
		t.Fatal(err)
	}
	center := taskcenter.NewService(taskcenter.NewSQLiteStore(migrations.Database()))
	service := NewWithStore(testAuth{}, NewRepository(migrations.Database()))
	service.TaskCenter = center
	item, err := service.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	central, err := center.Get(context.Background(), "u", "admin", item.ID)
	if err != nil || central.Source != taskcenter.SourceTransfer || central.Status != taskcenter.Queued {
		t.Fatalf("central create=%+v err=%v", central, err)
	}
	if _, err = service.Start(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Progress(item.ID, 1); err != nil {
		t.Fatal(err)
	}
	if _, err = service.Finalize(item.ID, "checksum"); err != nil {
		t.Fatal(err)
	}
	central, err = center.Get(context.Background(), "u", "admin", item.ID)
	if err != nil || central.Status != taskcenter.Success || central.Progress != 100 {
		t.Fatalf("central finish=%+v err=%v", central, err)
	}
}

func TestCancellingRunningTransferCancelsTaskCenterTask(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "transfer-cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = migrations.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "u", "u", "admin", "salt", "hash", 1, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Database().Exec(`INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, "a", "a", "192.0.2.1", 22, 3389, "linux", "test", "agent", "agent", nil, 1, now, now); err != nil {
		t.Fatal(err)
	}
	center := taskcenter.NewService(taskcenter.NewSQLiteStore(migrations.Database()))
	service := NewWithStore(testAuth{}, NewRepository(migrations.Database()))
	service.TaskCenter = center
	item, err := service.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	central, err := center.Get(context.Background(), "u", "admin", item.ID)
	if err != nil || central.Source != taskcenter.SourceTransfer || central.Status != taskcenter.Queued {
		t.Fatalf("central create=%+v err=%v", central, err)
	}
	if _, err = service.Start(item.ID); err != nil {
		t.Fatal(err)
	}
	// B4-11: running → cancelled used to be refused by the task center.
	if _, err = service.Cancel(item.ID); err != nil {
		t.Fatal(err)
	}
	central, err = center.Get(context.Background(), "u", "admin", item.ID)
	if err != nil || central.Status != taskcenter.Cancelled {
		t.Fatalf("central cancel=%+v err=%v", central, err)
	}
}

func TestServicePersistsAcknowledgedProgressBeforeFinalize(t *testing.T) {
	s := New(testAuth{})
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b", Size: 6})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Finalize(task.ID, "sum"); err == nil {
		t.Fatal("incomplete transfer finalized")
	}
	if _, err = s.Progress(task.ID, 3); err != nil {
		t.Fatal(err)
	}
	progress, err := s.Get(context.Background(), task.ID)
	if err != nil || progress.Transferred != 3 || progress.Status != Running {
		t.Fatalf("progress=%#v err=%v", progress, err)
	}
	if _, err = s.Progress(task.ID, 6); err != nil {
		t.Fatal(err)
	}
	completed, err := s.Finalize(task.ID, "sum")
	if err != nil || completed.Status != Success || completed.Transferred != 6 {
		t.Fatalf("completed=%#v err=%v", completed, err)
	}
}

func TestServiceRecoversRunningTasksAsInterrupted(t *testing.T) {
	s := New(testAuth{})
	task, err := s.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.RecoverInterrupted(context.Background()); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.Get(context.Background(), task.ID)
	if err != nil || recovered.Status != Interrupted {
		t.Fatalf("recovered=%#v err=%v", recovered, err)
	}
}

func TestSQLiteProgressUpdateWaitsForConcurrentWriter(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "transfers.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	service := NewWithStore(testAuth{}, NewRepository(migrations.Database()))
	task, err := service.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b", Size: 2})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Start(task.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	writer, err := migrations.Database().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.ExecContext(ctx, "INSERT INTO settings (key,value,updated_at) VALUES ('transfer-lock','value','2026-08-18T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, progressErr := service.Progress(task.ID, 1)
		result <- progressErr
	}()
	deadline := time.Now().Add(time.Second)
	for migrations.Database().Stats().InUse < 2 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if migrations.Database().Stats().InUse < 2 {
		t.Fatal("concurrent progress writer did not acquire a database connection")
	}
	select {
	case err := <-result:
		t.Fatalf("progress completed while the lock was held: %v", err)
	default:
	}
	if _, err := writer.ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("progress update should wait for the lock: %v", err)
	}
	persisted, err := service.Get(context.Background(), task.ID)
	if err != nil || persisted.Transferred != 1 || persisted.Status != Running {
		t.Fatalf("persisted progress = %#v, %v", persisted, err)
	}
}

// After a panel restart the task-center mirror is "interrupted", which it
// treats as final; the transfer itself must still resume.
func TestServiceResumesWhenTaskCenterMirrorIsFinal(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "transfer-resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = migrations.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, "u", "u", "admin", "salt", "hash", 1, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Database().Exec(`INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`, "a", "a", "192.0.2.1", 22, 3389, "linux", "test", "agent", "agent", nil, 1, now, now); err != nil {
		t.Fatal(err)
	}
	center := taskcenter.NewService(taskcenter.NewSQLiteStore(migrations.Database()))
	service := NewWithStore(testAuth{}, NewRepository(migrations.Database()))
	service.TaskCenter = center
	item, err := service.Create(context.Background(), Task{UserID: "u", SourceHostID: "a", DestinationHostID: "b", SourcePath: "/a", DestinationPath: "/b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = center.UpdateFields(context.Background(), "u", "admin", item.ID, taskcenter.Interrupted, 0, "panel restarted", ""); err != nil {
		t.Fatal(err)
	}
	started, err := service.Start(item.ID)
	if err != nil || started.Status != Running {
		t.Fatalf("start after the mirror became final = %+v, %v", started, err)
	}
}

func TestExistingTargetFailureSaysWhatToDo(t *testing.T) {
	text := describeFailure(errors.New("upload target already exists"))
	if !strings.Contains(text, "删除或改名后") || !strings.Contains(text, "delete or rename it") {
		t.Fatalf("reason %q", text)
	}
}
