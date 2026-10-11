package taskcenter

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Requires an explicitly provisioned disposable database. It creates only a
// uniquely named fixture schema; never point this at the production database.
func TestPostgresRetryReservationSerializesConcurrentClients(t *testing.T) {
	dsn := os.Getenv("PANEL_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("disposable PostgreSQL fixture not configured")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "retry_fixture_" + fmt.Sprintf("%d", time.Now().UnixNano())
	if _, err = admin.Exec(ctx, `CREATE SCHEMA `+schema); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := admin.Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`); err != nil {
			t.Errorf("fixture cleanup: %v", err)
		}
	}()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, err = pool.Exec(ctx, `CREATE TABLE tasks (
id text PRIMARY KEY, user_id text NOT NULL, source text NOT NULL, source_id text NOT NULL DEFAULT '', host_id text NOT NULL DEFAULT '', name text NOT NULL,
status text NOT NULL, progress integer NOT NULL, attempt integer NOT NULL, retry_of text NOT NULL DEFAULT '', cancel_requested boolean NOT NULL DEFAULT false,
lease_owner text NOT NULL DEFAULT '', lease_expires_at timestamptz, message text NOT NULL DEFAULT '', error_message text NOT NULL DEFAULT '',
created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, started_at timestamptz, finished_at timestamptz)`)
	if err != nil {
		t.Fatal(err)
	}
	db := postgres.OpenSQLDB(pool)
	defer db.Close()
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO tasks (id,user_id,source,name,status,progress,attempt,created_at,updated_at) VALUES ('parent','owner','software','install','failed',0,1,$1,$1)`, now); err != nil {
		t.Fatal(err)
	}
	const clients = 8
	ids := make(chan string, clients)
	errs := make(chan error, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store := NewPostgresStore(db)
			got, err := store.CreateRetry(ctx, Task{ID: uuid.NewString(), UserID: "owner", Source: SourceSoftware, SourceID: "original", HostID: "host", Name: "retry", Status: Queued, RetryOf: "parent", Attempt: 2, CreatedAt: now, UpdatedAt: now})
			if err != nil {
				errs <- err
			} else {
				ids <- got.ID
			}
		}()
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	unique := map[string]bool{}
	for id := range ids {
		unique[id] = true
	}
	if len(unique) != 1 {
		t.Fatalf("concurrent retry children: %v", unique)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM tasks WHERE retry_of='parent'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("retry rows=%d err=%v", count, err)
	}
	_, err = NewPostgresStore(db).CreateRetry(ctx, Task{ID: uuid.NewString(), UserID: "another-user", RetryOf: "parent"})
	if err != ErrNotFound {
		t.Fatalf("cross-user parent reservation: %v", err)
	}
}
