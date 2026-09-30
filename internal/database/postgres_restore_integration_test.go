//go:build integration

package database

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// Run only against the explicitly isolated fixture database using local peer
// authentication. No password-bearing DSN is passed on the process command line.
func TestPostgresRestoreSQLFailureRollsBack(t *testing.T) {
	dsn := os.Getenv("PANEL_PG_RESTORE_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated peer-authenticated PostgreSQL fixture DSN required")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Password != "" || cfg.Database != "server_panel_vmlab_debug_d952c0f6" || cfg.Host != "/var/run/postgresql" {
		t.Fatal("test requires the isolated local peer-authenticated fixture database")
	}
	if _, err := exec.LookPath("psql"); err != nil {
		t.Fatal("psql required for real restore regression")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatal("isolated PostgreSQL fixture connection failed")
	}
	defer conn.Close(context.Background())
	table := fmt.Sprintf("sp_restore_fixture_%d", time.Now().UnixNano())
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(cleanup, "DROP TABLE IF EXISTS public."+table); err != nil {
			t.Error("owned restore fixture cleanup failed")
		}
	}()
	file := filepath.Join(t.TempDir(), "restore.sql")
	run := func(sql string) error {
		t.Helper()
		if err := os.WriteFile(file, []byte(sql), 0600); err != nil {
			t.Fatal(err)
		}
		args := append(PostgresRestoreOptions(), "--no-password", "--dbname="+dsn, "--file="+file)
		// No SQL output or connection metadata is logged.
		return exec.CommandContext(ctx, "psql", args...).Run()
	}
	if err := run("CREATE TABLE public." + table + " (value integer); INSERT INTO public." + table + " VALUES (1); SELECT 1/0;"); err == nil {
		t.Fatal("SQL failure was reported successful")
	}
	var absent bool
	if err := conn.QueryRow(ctx, "SELECT to_regclass($1) IS NULL", "public."+table).Scan(&absent); err != nil || !absent {
		t.Fatal("failed restore left a partially created table")
	}
	if err := run("CREATE TABLE public." + table + " (value integer); INSERT INTO public." + table + " VALUES (7);"); err != nil {
		t.Fatal("valid restore failed")
	}
	var value int
	if err := conn.QueryRow(ctx, "SELECT value FROM public."+table).Scan(&value); err != nil || value != 7 {
		t.Fatal("valid restore did not commit expected data")
	}
}
