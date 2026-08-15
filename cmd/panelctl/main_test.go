package main

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/auth"
	_ "modernc.org/sqlite"
)

func TestAdminCreateReadsPasswordOnlyFromStandardInputAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	var output bytes.Buffer
	if err := run([]string{"--db", path, "admin", "create", "--username", "v4-test-admin"}, bytes.NewBufferString(" leading and trailing "), &output); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if output.String() != "admin created\n" {
		t.Fatalf("unexpected output %q", output.String())
	}
	database, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := auth.NewService(auth.NewSQLiteStore(database), 0)
	if _, _, err = service.Login(context.Background(), "v4-test-admin", " leading and trailing "); err != nil {
		t.Fatalf("bootstrapped admin cannot login: %v", err)
	}
	output.Reset()
	if err = run([]string{"--db", path, "admin", "create", "--username", "v4-test-admin"}, bytes.NewBufferString("different-password\n"), &output); err != nil {
		t.Fatalf("repeat bootstrap: %v", err)
	}
	if output.String() != "admin already exists\n" {
		t.Fatalf("unexpected idempotent output %q", output.String())
	}
	if _, _, err = service.Login(context.Background(), "v4-test-admin", "different-password"); err == nil {
		t.Fatal("existing administrator password must not be overwritten")
	}
}

func TestAdministrativeCommandsRequireExplicitDatabaseLocation(t *testing.T) {
	var output bytes.Buffer
	if err := run([]string{"agent", "enrollment", "create"}, bytes.NewBuffer(nil), &output); err == nil {
		t.Fatal("administrative command must refuse an implicit relative database")
	}
}

func TestEnrollmentCreatePrintsOnceAndPersistsOnlyHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	var output bytes.Buffer
	if err := run([]string{"--db", path, "agent", "enrollment", "create"}, bytes.NewBuffer(nil), &output); err != nil {
		t.Fatalf("create enrollment: %v", err)
	}
	token := bytes.TrimSpace(output.Bytes())
	if len(token) == 0 {
		t.Fatal("expected enrollment token")
	}
	database, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var stored string
	if err = database.QueryRow("SELECT token_hash FROM agent_enrollments").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == string(token) || stored == "" {
		t.Fatal("plaintext enrollment token must not be stored")
	}
}
