package software

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
)

func TestSoftwareCancellationKeepsTaskCenterConsistent(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err = db.Database().Exec(`INSERT INTO users(id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES('admin','admin','admin','salt','hash',1,?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Database().Exec(`INSERT INTO hosts(id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,enabled,created_at,updated_at) VALUES('linux','Linux','192.0.2.10',22,3389,'linux','test','agent','agent',1,?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	access := hosts.NewAccessResolver(hosts.NewMemoryRepository(hosts.Host{ID: "linux", OS: "linux", ConnectionMode: "agent", Enabled: true}), nil)
	s := NewService(access, NewSQLiteStore(db.Database()), preflightExecutor{})
	s.TaskCenter = taskcenter.NewService(taskcenter.NewSQLiteStore(db.Database()))
	ctx := context.Background()
	actor := hosts.User{ID: "admin", Role: "admin"}
	item, err := s.Create(ctx, actor, "linux", "install", "python", "system", DefaultTargetDir)
	if err != nil {
		t.Fatal(err)
	}
	running, err := s.Store.MarkRunning(ctx, item.ID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.syncLifecycle(ctx, running); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Cancel(ctx, actor, item.ID); err != nil {
		t.Fatal(err)
	}
	central, err := s.TaskCenter.Get(ctx, actor.ID, actor.Role, item.ID)
	if err != nil || central.Status != taskcenter.Cancelling || !central.CancelRequested {
		t.Fatalf("cancel intent=%+v, %v", central, err)
	}
	// A progress snapshot obtained before cancellation must not regress it.
	if err = s.syncLifecycle(ctx, running); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Store.Finish(ctx, item.ID, Cancelled, "cancelled", "TASK_CANCELLED", "cancelled", "cancelled", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = s.syncLifecycle(ctx, running); err != nil {
		t.Fatal(err)
	}
	central, err = s.TaskCenter.Get(ctx, actor.ID, actor.Role, item.ID)
	if err != nil || central.Status != taskcenter.Cancelled {
		t.Fatalf("terminal=%+v, %v", central, err)
	}
	for _, mode := range []string{"queued", "recovered-running"} {
		t.Run(mode, func(t *testing.T) {
			item, err := s.Create(ctx, actor, "linux", "install", "python", "system", DefaultTargetDir)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "recovered-running" {
				item, err = s.Store.MarkRunning(ctx, item.ID, time.Now())
				if err != nil {
					t.Fatal(err)
				}
				if err = s.syncLifecycle(ctx, item); err != nil {
					t.Fatal(err)
				}
			}
			// Simulate process loss before the intent/terminal state is mirrored.
			if _, _, err = s.Store.Cancel(ctx, item.ID, time.Now()); err != nil {
				t.Fatal(err)
			}
			if mode == "recovered-running" {
				if _, err = s.Store.Finish(ctx, item.ID, Cancelled, "cancelled", "TASK_CANCELLED", "cancelled", "cancelled", nil, time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			if err = s.syncLifecycle(ctx, item); err != nil {
				t.Fatal(err)
			}
			central, err := s.TaskCenter.Get(ctx, actor.ID, actor.Role, item.ID)
			if err != nil || central.Status != taskcenter.Cancelled || !central.CancelRequested {
				t.Fatalf("recovered=%+v, %v", central, err)
			}
		})
	}
}
