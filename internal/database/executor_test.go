package database

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestCommandForUsesClosedDatabaseActions(t *testing.T) {
	request := protocol.DatabaseRequest{Action: "create_database", Engine: "mariadb", Port: 13306, AdminUsername: "root", Database: "panel_test", Confirm: true}
	command, err := commandFor(request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, "CREATE DATABASE `panel_test`") || strings.Contains(command, "sh -c") {
		t.Fatalf("unexpected fixed command: %s", command)
	}
	request.Action = "arbitrary_shell"
	if _, err = commandFor(request); err == nil {
		t.Fatal("arbitrary action was accepted")
	}
	grant, err := commandFor(protocol.DatabaseRequest{Action: "grant", Engine: "mariadb", Port: 13306, AdminUsername: "dapeng", Database: "v7_accept_db", User: "v7_accept_user", Confirm: true})
	if err != nil || !strings.Contains(grant, "--execute='GRANT ALL PRIVILEGES ON `v7_accept_db`.* TO") || strings.Contains(grant, "--execute=\"GRANT") {
		t.Fatalf("grant command=%q err=%v", grant, err)
	}
	size, err := commandFor(protocol.DatabaseRequest{Action: "size", Engine: "mariadb", Port: 13306, AdminUsername: "dapeng", Database: "v7_accept_db"})
	if err != nil || !strings.Contains(size, "information_schema.tables") || !strings.Contains(size, "v7_accept_db") {
		t.Fatalf("size command=%q err=%v", size, err)
	}
}

func TestParseResponseListsDatabasesAndUsers(t *testing.T) {
	databases := ParseResponse(protocol.DatabaseRequest{Action: "list_databases"}, "mysql\napp\n")
	if len(databases.Databases) != 2 || databases.Databases[1].Name != "app" {
		t.Fatalf("databases=%#v", databases.Databases)
	}
	users := ParseResponse(protocol.DatabaseRequest{Action: "list_users"}, "alice\t%\n")
	if len(users.Users) != 1 || users.Users[0].Name != "alice" || users.Users[0].Host != "%" {
		t.Fatalf("users=%#v", users.Users)
	}
}

func TestCommandForSupportsPostgresBackupAndRestoreWithoutSecrets(t *testing.T) {
	backupRequest := protocol.DatabaseRequest{Action: "backup", Engine: "postgresql", Port: 5432, AdminUsername: "postgres", AdminPassword: "secret-value", Database: "panel_test", BackupPath: "/var/lib/server-panel/data/backups/panel.sql"}
	backup, err := commandFor(backupRequest)
	if err != nil || !strings.Contains(backup, "pg_dump") || !strings.Contains(backup, "--format=p") || strings.Contains(backup, backupRequest.AdminPassword) {
		t.Fatalf("postgres backup command=%q err=%v", backup, err)
	}
	restoreRequest := backupRequest
	restoreRequest.Action = "restore"
	restoreRequest.RestoreDatabase = "panel_restore"
	restoreRequest.ExpectedSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	restoreRequest.Confirm = true
	restore, err := commandFor(restoreRequest)
	if err != nil || !strings.Contains(restore, "psql") || !strings.Contains(restore, "--no-psqlrc") || !strings.Contains(restore, "--set=ON_ERROR_STOP=1") || !strings.Contains(restore, "--single-transaction") || !strings.Contains(restore, "--file=") || strings.Contains(restore, restoreRequest.AdminPassword) {
		t.Fatalf("postgres restore command=%q err=%v", restore, err)
	}
}

func TestSecretStdinFallbackKeepsPasswordOutOfCommand(t *testing.T) {
	cmd, payload := secretStdinFallback("MYSQL_PWD", "s3cr3t'\"$pass", "mysql -e 'SELECT 1'")
	if strings.Contains(cmd, "s3cr3t") {
		t.Fatalf("password leaked into command: %q", cmd)
	}
	if !strings.HasPrefix(cmd, "IFS= read -r MYSQL_PWD; export MYSQL_PWD; ") {
		t.Fatalf("unexpected wrapper: %q", cmd)
	}
	if string(payload) != "s3cr3t'\"$pass\n" {
		t.Fatalf("unexpected stdin payload: %q", string(payload))
	}

	multiCmd, multiPayload := secretStdinFallback("PGPASSWORD", "line1\nline2", "psql -c 'SELECT 1'")
	if strings.Contains(multiCmd, "line1") || !strings.Contains(multiCmd, "base64 -d") || len(multiPayload) == 0 {
		t.Fatalf("multiline fallback leaked or invalid: cmd=%q payload=%q", multiCmd, string(multiPayload))
	}
}
