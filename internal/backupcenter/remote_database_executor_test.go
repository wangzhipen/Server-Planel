package backupcenter

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestRemoteDatabaseCommandForPostgresDoesNotExposePassword(t *testing.T) {
	request := protocol.DatabaseRequest{Action: "backup", Engine: "postgresql", Port: 5432, AdminUsername: "backup_admin", AdminPassword: "secret-value", Database: "app_db", BackupPath: "/var/lib/server-panel/data/backups/v88-backup.sql"}
	command, err := remoteDatabaseCommand(request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(command, "pg_dump") || !strings.Contains(command, "--format=p") || strings.Contains(command, request.AdminPassword) {
		t.Fatalf("postgres backup command = %q", command)
	}

	hash := strings.Repeat("a", 64)
	restore, err := remoteDatabaseCommand(protocol.DatabaseRequest{Action: "restore", Engine: "postgresql", Port: 5432, AdminUsername: "backup_admin", AdminPassword: request.AdminPassword, Database: "app_db", RestoreDatabase: "app_restore", BackupPath: request.BackupPath, ExpectedSHA256: hash})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(restore, "psql") || !strings.Contains(restore, "--no-psqlrc") || !strings.Contains(restore, "--set=ON_ERROR_STOP=1") || !strings.Contains(restore, "--single-transaction") || !strings.Contains(restore, "--file=") || strings.Contains(restore, request.AdminPassword) {
		t.Fatalf("postgres restore command = %q", restore)
	}
}

func TestRemoteDatabaseCommandRejectsUnsafePostgresIdentifiers(t *testing.T) {
	_, err := remoteDatabaseCommand(protocol.DatabaseRequest{Action: "status", Engine: "postgresql", Port: 5432, AdminUsername: "admin", Database: "app;drop"})
	if err == nil {
		t.Fatal("unsafe database identifier must be rejected")
	}
}
