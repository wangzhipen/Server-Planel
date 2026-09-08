package appcenter

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestSQLiteOperationLeaseClaimsAcrossRepositories(t *testing.T) {
	ctx := context.Background()
	dsn := "file:app-operation-lease-test?mode=memory&cache=shared"
	first, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if _, err := first.ExecContext(ctx, `CREATE TABLE app_operation_leases (instance_id TEXT PRIMARY KEY, owner TEXT NOT NULL, operation TEXT NOT NULL, version INTEGER NOT NULL, lease_until TEXT NOT NULL, updated_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	a := NewSQLiteInstanceRepository(first).(OperationLeaseStore)
	b := NewSQLiteInstanceRepository(second).(OperationLeaseStore)
	now := time.Date(2026, 9, 9, 0, 0, 0, 0, time.UTC)
	version, err := a.ClaimOperation(ctx, "instance-1", "server-a", "upgrade", now, time.Minute)
	if err != nil || version != 1 {
		t.Fatalf("first claim version=%d err=%v", version, err)
	}
	if _, err := b.ClaimOperation(ctx, "instance-1", "server-b", "upgrade", now.Add(10*time.Second), time.Minute); !errors.Is(err, ErrConflict) {
		t.Fatalf("second active claim err=%v, want conflict", err)
	}
	if err := a.ReleaseOperation(ctx, "instance-1", "server-a", version); err != nil {
		t.Fatal(err)
	}
	version, err = b.ClaimOperation(ctx, "instance-1", "server-b", "upgrade", now.Add(20*time.Second), time.Minute)
	if err != nil || version != 3 {
		t.Fatalf("claim after release version=%d err=%v", version, err)
	}
	if _, err := a.ClaimOperation(ctx, "instance-1", "server-a", "rollback", now.Add(2*time.Minute), time.Minute); err != nil {
		t.Fatalf("expired lease was not reclaimable: %v", err)
	}
	if err := b.ReleaseOperation(ctx, "instance-1", "server-b", version); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale release err=%v, want conflict", err)
	}
}

func TestMemoryOperationLeaseReclaimsExpiredOwner(t *testing.T) {
	store := NewMemoryInstanceRepository().(OperationLeaseStore)
	now := time.Date(2026, 9, 9, 0, 0, 0, 0, time.UTC)
	if _, err := store.ClaimOperation(context.Background(), "instance-1", "server-a", "install", now, time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ClaimOperation(context.Background(), "instance-1", "server-b", "install", now.Add(500*time.Millisecond), time.Second); !errors.Is(err, ErrConflict) {
		t.Fatalf("active memory lease err=%v, want conflict", err)
	}
	if version, err := store.ClaimOperation(context.Background(), "instance-1", "server-b", "install", now.Add(2*time.Second), time.Second); err != nil || version != 2 {
		t.Fatalf("expired memory lease version=%d err=%v", version, err)
	}
}
