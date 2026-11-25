package backupcenter

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/dapenginfo/server-panel-v4/internal/panelbackup"
	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

// Requires an explicitly provisioned disposable PostgreSQL whose account may
// create databases. It creates and drops its own fixture database and the
// drill's throwaway one; never point it at a panel's database.
func TestPanelDrillRestoresARealDumpIntoAThrowawayDatabase(t *testing.T) {
	dsn := os.Getenv("PANEL_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("disposable PostgreSQL fixture not configured")
	}
	if _, err := exec.LookPath("pg_dump"); err != nil {
		t.Skip("pg_dump not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	name := fmt.Sprintf("panel_drill_fixture_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = admin.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	}()
	parsed, _ := url.Parse(dsn)
	fixture := *parsed
	fixture.Path = "/" + name
	db, err := sql.Open("pgx", fixture.String())
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"CREATE TABLE users (id text PRIMARY KEY)", "CREATE TABLE hosts (id text PRIMARY KEY)", "CREATE TABLE settings (key text PRIMARY KEY, value text)",
		"INSERT INTO users VALUES ('u1'), ('u2')", "INSERT INTO hosts VALUES ('h1'), ('h2'), ('h3')", "INSERT INTO settings VALUES ('a', 'b')",
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	// The store's SQL through the bridge the panel runs on (its two
	// tables then go into the dump too: 5 tables in all).
	pool, err := postgres.NewPool(ctx, fixture.String(), postgres.PoolOptions{AllowRemote: true, AllowSuperuser: true})
	if err != nil {
		t.Fatal(err)
	}
	bridged := postgres.OpenSQLDB(pool)
	exercisePanelDrillStore(t, NewSQLPanelDrillStore(bridged))
	_ = bridged.Close()
	pool.Close()
	dumpPath := filepath.Join(t.TempDir(), "database.dump")
	password, _ := parsed.User.Password()
	command := exec.CommandContext(ctx, "pg_dump", "--format=custom", "--no-owner", "--no-privileges", "--file", dumpPath, "--host", parsed.Hostname(), "--port", parsed.Port(), "--username", parsed.User.Username(), name)
	command.Env = append(os.Environ(), "PGPASSWORD="+password)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("pg_dump: %v %s", err, output)
	}
	dump, err := os.ReadFile(dumpPath)
	if err != nil {
		t.Fatal(err)
	}

	for _, broken := range []bool{false, true} {
		body := dump
		if broken {
			body = dump[:len(dump)/2]
		}
		f := newDrillFixture(t, true, testBundleFiles(t, body))
		f.drills.Verify = nil // the real panelbackup.VerifyDump
		f.drills.DSN = dsn
		f.drills.Tools = panelbackup.RestoreTools()
		f.drills.RunDue(ctx)
		drills, _ := f.drills.Store.ListPanelDrills(ctx, "", 10)
		if len(drills) != 1 {
			t.Fatalf("drills %+v", drills)
		}
		drill := drills[0]
		if broken {
			if drill.Status != PanelDrillFailed || drill.Checks[len(drill.Checks)-1].Name != "database" {
				t.Fatalf("a cut dump passed: %+v", drill)
			}
			continue
		}
		if drill.Status != PanelDrillPassed || drill.Tables != 5 || drill.Rows["users"] != 2 || drill.Rows["hosts"] != 3 {
			t.Fatalf("drill %+v", drill)
		}
		t.Logf("real trial restore: %s in %d ms", drill.Checks[2].Detail, drill.DurationMs)
	}
	var left int
	if err := admin.QueryRowContext(ctx, "SELECT count(*) FROM pg_database WHERE datname LIKE 'server_panel_restore_check_%'").Scan(&left); err != nil || left != 0 {
		t.Fatalf("throwaway databases left behind: %d %v", left, err)
	}
}
