package main

import (
	"bytes"
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	t.Setenv("PANEL_V4_DB_PATH", "")
	t.Setenv("PANEL_DATABASE_URL", "")
	var output bytes.Buffer
	err := run([]string{"agent", "enrollment", "create"}, bytes.NewBuffer(nil), &output)
	if err == nil || !strings.Contains(err.Error(), "PANEL_DATABASE_URL") {
		t.Fatalf("administrative command must refuse an implicit relative database, got: %v", err)
	}
}

func TestPostgresDatabaseURLRejectsRemoteHostByDefault(t *testing.T) {
	t.Setenv("PANEL_V4_DB_PATH", "")
	t.Setenv("PANEL_DATABASE_URL", "")
	t.Setenv("PANEL_DATABASE_ALLOW_REMOTE", "")
	var output bytes.Buffer
	err := run([]string{"--database-url", "postgres://panel:secret@10.0.0.5:5432/panel?sslmode=disable", "admin", "reset-password", "--username", "admin"}, bytes.NewBuffer(nil), &output)
	if err == nil {
		t.Fatal("expected remote PostgreSQL URL to be rejected without --allow-remote-db")
	}
}

func TestExplicitSQLiteFlagOverridesEnvDatabaseURL(t *testing.T) {
	t.Setenv("PANEL_DATABASE_URL", "postgres://panel:secret@10.0.0.5:5432/panel?sslmode=disable")
	path := filepath.Join(t.TempDir(), "panel.db")
	var output bytes.Buffer
	if err := run([]string{"--db", path, "agent", "enrollment", "create"}, bytes.NewBuffer(nil), &output); err != nil {
		t.Fatalf("explicit --db should override PANEL_DATABASE_URL: %v", err)
	}
	if len(bytes.TrimSpace(output.Bytes())) == 0 {
		t.Fatal("expected enrollment token")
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

func TestAdminResetPasswordIssuesSingleUsePasswordAndAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	var output bytes.Buffer
	if err := run([]string{"--db", path, "admin", "create", "--username", "recovery-admin"}, bytes.NewBufferString("old-password\n"), &output); err != nil {
		t.Fatalf("create admin: %v", err)
	}

	output.Reset()
	if err := run([]string{"--db", path, "admin", "reset-password", "--username", "recovery-admin"}, bytes.NewBuffer(nil), &output); err != nil {
		t.Fatalf("reset admin password: %v", err)
	}
	temporaryPassword := fieldValue(output.String(), "temporary password: ")
	if temporaryPassword == "" {
		t.Fatalf("recovery output did not contain a temporary password: %q", output.String())
	}
	if fieldValue(output.String(), "expires at: ") == "" {
		t.Fatalf("recovery output did not contain an expiry: %q", output.String())
	}

	database, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := auth.NewService(auth.NewSQLiteStore(database), 0)
	if _, _, err = service.Login(context.Background(), "recovery-admin", temporaryPassword); err != nil {
		t.Fatalf("temporary password should authenticate once: %v", err)
	}
	if _, _, err = service.Login(context.Background(), "recovery-admin", temporaryPassword); err == nil {
		t.Fatal("temporary password must be single-use")
	}

	var action, target, username, message string
	if err = database.QueryRow("SELECT action, target, username, message FROM audit_events WHERE action = 'admin.password_reset'").Scan(&action, &target, &username, &message); err != nil {
		t.Fatalf("read recovery audit: %v", err)
	}
	if action != "admin.password_reset" || target != "recovery-admin" || username == "" {
		t.Fatalf("unexpected recovery audit: action=%q target=%q username=%q", action, target, username)
	}
	if strings.Contains(strings.ToLower(message), "password") || strings.Contains(message, temporaryPassword) {
		t.Fatalf("recovery audit contains sensitive material: %q", message)
	}
}

func TestAdminResetPasswordRequiresLocalAbsoluteDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	var output bytes.Buffer
	if err := run([]string{"--db", path, "admin", "create", "--username", "recovery-admin"}, bytes.NewBufferString("old-password\n"), &output); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	if err := run([]string{"--db", filepath.Base(path), "admin", "reset-password", "--username", "recovery-admin"}, bytes.NewBuffer(nil), &output); err == nil {
		t.Fatal("admin recovery must reject a relative database path")
	}
}

func TestAdminResetPasswordRejectsMemberAndSetPasswordClearsConsumedMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	var output bytes.Buffer
	if err := run([]string{"--db", path, "admin", "create", "--username", "recovery-admin"}, bytes.NewBufferString("old-password\n"), &output); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	database, err := sql.Open("sqlite", filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	service := auth.NewService(auth.NewSQLiteStore(database), 0)
	member, err := service.CreateUser(context.Background(), "recovery-member", "member-password", "member")
	if err != nil {
		t.Fatalf("create member: %v", err)
	}
	output.Reset()
	if err = run([]string{"--db", path, "admin", "reset-password", "--username", member.Username}, bytes.NewBuffer(nil), &output); err == nil {
		t.Fatal("admin recovery must reject a member")
	}

	if _, err = service.ResetAdminPassword(context.Background(), "recovery-admin", "temporary", time.Now().Add(time.Minute)); err != nil {
		t.Fatalf("reset admin password directly: %v", err)
	}
	if _, _, err = service.Login(context.Background(), "recovery-admin", "temporary"); err != nil {
		t.Fatalf("temporary password login: %v", err)
	}
	users, err := service.ListUsers(context.Background())
	if err != nil || len(users) != 2 {
		t.Fatalf("list users: users=%v err=%v", users, err)
	}
	var adminID string
	for _, user := range users {
		if user.Username == "recovery-admin" {
			adminID = user.ID
		}
	}
	if adminID == "" {
		t.Fatal("recovery administrator missing from user list")
	}
	if err = service.SetPassword(context.Background(), adminID, "normal-password"); err != nil {
		t.Fatalf("restore normal password: %v", err)
	}
	if _, _, err = service.Login(context.Background(), "recovery-admin", "normal-password"); err != nil {
		t.Fatalf("normal password should work after explicit set: %v", err)
	}
}

func fieldValue(output, prefix string) string {
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(line, prefix))
		}
	}
	return ""
}
