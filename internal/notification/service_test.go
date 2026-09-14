package notification

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func testStore(t *testing.T) *SQLiteStore {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "panel.db")
	m, err := migration.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('user-a','a','member','salt','hash',1,'2026-01-01','2026-01-01'),('user-b','b','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return NewSQLiteStore(m.Database())
}

func TestReadStateIsUserScopedAndIdempotent(t *testing.T) {
	store := testStore(t)
	service := NewService(store)
	now := time.Date(2026, 9, 15, 1, 2, 3, 0, time.UTC)
	if err := service.MarkRead(context.Background(), "user-a", "task:1", now); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRead(context.Background(), "user-a", "task:1", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRead(context.Background(), "user-b", "task:1", now); err != nil {
		t.Fatal(err)
	}
	a, err := service.List(context.Background(), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 1 || a[0].NotificationID != "task:1" || !a[0].ReadAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("unexpected user-a state: %#v", a)
	}
	b, err := service.List(context.Background(), "user-b")
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != 1 || b[0].NotificationID != "task:1" {
		t.Fatalf("unexpected user-b state: %#v", b)
	}
	if err := service.MarkUnread(context.Background(), "user-a", "task:1"); err != nil {
		t.Fatal(err)
	}
	a, err = service.List(context.Background(), "user-a")
	if err != nil || len(a) != 0 {
		t.Fatalf("mark unread failed: %#v %v", a, err)
	}
}

func TestMarkAllReadAndMissingSourceAreSafe(t *testing.T) {
	store := testStore(t)
	service := NewService(store)
	if err := service.MarkAllRead(context.Background(), "user-a", []string{"missing:1", "task:1", "task:1"}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	states, err := service.List(context.Background(), "user-a")
	if err != nil {
		t.Fatal(err)
	}
	if len(states) != 2 {
		t.Fatalf("states=%d want 2", len(states))
	}
	if err := service.MarkRead(context.Background(), " user-a ", " task:2 ", time.Time{}); err != nil {
		t.Fatal(err)
	}
	states, err = service.List(context.Background(), "user-a")
	if err != nil || len(states) != 3 || states[0].NotificationID != "task:2" {
		t.Fatalf("trimmed state=%#v err=%v", states, err)
	}
	if err := service.MarkAllRead(context.Background(), "user-a", nil, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := service.MarkRead(context.Background(), "", "task:1", time.Now()); err != ErrInvalid {
		t.Fatalf("invalid user error=%v", err)
	}
	if err := service.MarkRead(context.Background(), "user-a", "", time.Now()); err != ErrInvalid {
		t.Fatalf("invalid id error=%v", err)
	}
}

func TestNotificationSchemaForeignKey(t *testing.T) {
	store := testStore(t)
	var count int
	err := store.DB.QueryRow(`SELECT COUNT(*) FROM notification_read_state`).Scan(&count)
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("count=%d", count)
	}
	var db *sql.DB = store.DB
	var version int
	if err := db.QueryRow(`SELECT version FROM schema_version ORDER BY applied_at DESC LIMIT 1`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != migration.CurrentSchemaVersion {
		t.Fatalf("schema=%d want=%d", version, migration.CurrentSchemaVersion)
	}
}

func TestReadStateSurvivesDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	first, err := migration.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('restart-user','restart','member','salt','hash',1,'2026-01-01','2026-01-01')`); err != nil {
		first.Close()
		t.Fatal(err)
	}
	if err := NewService(NewSQLiteStore(first.Database())).MarkRead(context.Background(), "restart-user", "restart:1", time.Now().UTC()); err != nil {
		first.Close()
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := migration.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	states, err := NewService(NewSQLiteStore(second.Database())).List(context.Background(), "restart-user")
	if err != nil || len(states) != 1 || states[0].NotificationID != "restart:1" {
		t.Fatalf("reopened state=%#v err=%v", states, err)
	}
}

func TestConcurrentMarksRemainIdempotent(t *testing.T) {
	store := testStore(t)
	service := NewService(store)
	var group sync.WaitGroup
	for i := 0; i < 16; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := service.MarkRead(context.Background(), "user-a", "concurrent:1", time.Now().UTC()); err != nil {
				t.Errorf("mark read: %v", err)
			}
		}()
	}
	group.Wait()
	states, err := service.List(context.Background(), "user-a")
	if err != nil || len(states) != 1 || states[0].NotificationID != "concurrent:1" {
		t.Fatalf("concurrent state=%#v err=%v", states, err)
	}
}
