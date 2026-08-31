package database

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestValidateRequestRejectsShellAndSQLInjection(t *testing.T) {
	base := protocol.DatabaseRequest{Action: "create_database", Engine: "mariadb", Port: 13306, AdminUsername: "root", Database: "panel_test", Confirm: true}
	for name, request := range map[string]protocol.DatabaseRequest{
		"command injection in identifier": func() protocol.DatabaseRequest { r := base; r.Database = "panel; DROP DATABASE app"; return r }(),
		"invalid admin username":          func() protocol.DatabaseRequest { r := base; r.AdminUsername = "root --"; return r }(),
		"newline password":                func() protocol.DatabaseRequest { r := base; r.AdminPassword = "bad\nvalue"; return r }(),
		"backup traversal": func() protocol.DatabaseRequest {
			r := base
			r.Action = "backup"
			r.BackupPath = "/opt/server-panel/acceptance/v7/../outside.sql"
			return r
		}(),
	} {
		if err := ValidateRequest(request, []string{"/opt/server-panel/acceptance/v7"}); err == nil {
			t.Fatalf("%s was accepted", name)
		}
	}
}

func TestValidateRequestRequiresConfirmationAndChecksum(t *testing.T) {
	root := "/opt/server-panel/acceptance/v7"
	request := protocol.DatabaseRequest{Action: "restore", Engine: "mysql", Port: 13306, AdminUsername: "root", Database: "panel_test", RestoreDatabase: "panel_restore", BackupPath: root + "/panel.sql", Confirm: true}
	if err := ValidateRequest(request, []string{root}); err == nil {
		t.Fatal("restore without checksum was accepted")
	}
	request.ExpectedSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := ValidateRequest(request, []string{root}); err != nil {
		t.Fatalf("valid restore rejected: %v", err)
	}
}

func TestValidateRequestAcceptsPostgresBackupAndRestore(t *testing.T) {
	root := "/var/lib/server-panel/data/backups"
	backup := protocol.DatabaseRequest{Action: "backup", Engine: "postgres", Port: 5432, AdminUsername: "postgres", Database: "panel_test", BackupPath: root + "/panel.sql"}
	if err := ValidateRequest(backup, []string{root}); err != nil {
		t.Fatalf("postgres backup rejected: %v", err)
	}
	restore := backup
	restore.Action = "restore"
	restore.RestoreDatabase = "panel_restore"
	restore.ExpectedSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	restore.Confirm = true
	if err := ValidateRequest(restore, []string{root}); err != nil {
		t.Fatalf("postgres restore rejected: %v", err)
	}
	if NormalizeEngine("postgres") != "postgresql" || NormalizeEngine("postgresql") != "postgresql" {
		t.Fatal("postgres engine aliases were not normalized")
	}
}
