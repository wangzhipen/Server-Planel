package appcenter

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestSQLiteInstanceRepositoryKeepsLegacyEmptyHealthTimestamp(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:app-instance-health-timestamp?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `CREATE TABLE app_instances (
		id TEXT PRIMARY KEY, template_id TEXT NOT NULL, template_version TEXT NOT NULL,
		name TEXT NOT NULL, host_id TEXT NOT NULL, deployment_task_id TEXT,
		status TEXT NOT NULL, runtime_type TEXT NOT NULL, compose_project TEXT NOT NULL DEFAULT '',
		compose_file TEXT NOT NULL DEFAULT '', ports_json JSONB NOT NULL, volumes_json JSONB NOT NULL,
		health_status TEXT NOT NULL, health_reason TEXT NOT NULL, health_checked_at TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}

	repository := NewSQLiteInstanceRepository(db)
	created, err := repository.Create(ctx, AppInstance{
		ID: "app-instance-health-null", TemplateID: "nginx", TemplateVersion: "1.0.0",
		Name: "health timestamp regression", HostID: "host-test", Status: "pending", RuntimeType: "compose",
		Health: AppHealth{Status: "unknown"},
	})
	if err != nil {
		t.Fatalf("create with unknown health should store SQL NULL: %v", err)
	}
	var isNull bool
	if err := db.QueryRowContext(ctx, `SELECT health_checked_at IS NULL FROM app_instances WHERE id=?`, created.ID).Scan(&isNull); err != nil {
		t.Fatal(err)
	}
	if isNull {
		t.Fatal("legacy SQLite health timestamp must remain a non-null text value")
	}
	var rawCheckedAt string
	if err := db.QueryRowContext(ctx, `SELECT health_checked_at FROM app_instances WHERE id=?`, created.ID).Scan(&rawCheckedAt); err != nil {
		t.Fatal(err)
	}
	if rawCheckedAt != "" {
		t.Fatalf("missing SQLite health timestamp = %q, want empty text", rawCheckedAt)
	}
	loaded, err := repository.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("read instance with nullable health timestamp: %v", err)
	}
	if loaded.Health.CheckedAt != "" {
		t.Fatalf("missing health timestamp became %q", loaded.Health.CheckedAt)
	}

	checkedAt := "2026-10-01T12:30:45.123456789+08:00"
	loaded.Health = AppHealth{Status: "healthy", CheckedAt: checkedAt}
	if _, err := repository.Update(ctx, loaded); err != nil {
		t.Fatalf("update with health timestamp: %v", err)
	}
	loaded, err = repository.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("read updated instance: %v", err)
	}
	got, err := time.Parse(time.RFC3339Nano, loaded.Health.CheckedAt)
	if err != nil {
		t.Fatalf("parse health timestamp %q: %v", loaded.Health.CheckedAt, err)
	}
	want, _ := time.Parse(time.RFC3339Nano, checkedAt)
	if !got.Equal(want) {
		t.Fatalf("health timestamp = %s, want instant %s", got, want)
	}
}

func TestPostgresInstanceRepositoryUsesNullForMissingHealthTimestamp(t *testing.T) {
	ctx := context.Background()
	db, err := sql.Open("sqlite", "file:app-instance-postgres-health-timestamp?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(ctx, `CREATE TABLE app_instances (
		id TEXT PRIMARY KEY, template_id TEXT NOT NULL, template_version TEXT NOT NULL,
		name TEXT NOT NULL, host_id TEXT NOT NULL, deployment_task_id TEXT,
		status TEXT NOT NULL, runtime_type TEXT NOT NULL, compose_project TEXT NOT NULL DEFAULT '',
		compose_file TEXT NOT NULL DEFAULT '', ports_json JSONB NOT NULL, volumes_json JSONB NOT NULL,
		health_status TEXT NOT NULL, health_reason TEXT NOT NULL, health_checked_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}

	repository := NewPostgresInstanceRepository(db)
	created, err := repository.Create(ctx, AppInstance{
		ID: "app-instance-postgres-health-null", TemplateID: "nginx", TemplateVersion: "1.0.0",
		Name: "postgres health timestamp regression", HostID: "host-test", Status: "pending", RuntimeType: "compose",
		Health: AppHealth{Status: "unknown"},
	})
	if err != nil {
		t.Fatalf("create with unknown health should store SQL NULL in PostgreSQL mode: %v", err)
	}
	var isNull bool
	if err := db.QueryRowContext(ctx, `SELECT health_checked_at IS NULL FROM app_instances WHERE id=?`, created.ID).Scan(&isNull); err != nil {
		t.Fatal(err)
	}
	if !isNull {
		t.Fatal("missing PostgreSQL health check timestamp was not stored as SQL NULL")
	}
	if _, err := repository.Get(ctx, created.ID); err != nil {
		t.Fatalf("read instance with PostgreSQL NULL health timestamp: %v", err)
	}
}

func TestNullableAppTimestampAcceptsPostgresTimeValue(t *testing.T) {
	want := time.Date(2026, 10, 1, 4, 30, 45, 123456789, time.UTC)
	var timestamp nullableAppTimestamp
	if err := timestamp.Scan(want); err != nil {
		t.Fatalf("scan native PostgreSQL time.Time: %v", err)
	}
	if !timestamp.Valid || !timestamp.Time.Equal(want) {
		t.Fatalf("scanned timestamp = %#v, want valid %s", timestamp, want)
	}
	if err := timestamp.Scan(nil); err != nil {
		t.Fatalf("scan SQL NULL: %v", err)
	}
	if timestamp.Valid {
		t.Fatal("SQL NULL timestamp was marked valid")
	}
}
