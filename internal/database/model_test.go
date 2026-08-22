package database

import (
	"path/filepath"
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
	root := t.TempDir()
	request := protocol.DatabaseRequest{Action: "restore", Engine: "mysql", Port: 13306, AdminUsername: "root", Database: "panel_test", RestoreDatabase: "panel_restore", BackupPath: filepath.Join(root, "panel.sql"), Confirm: true}
	if err := ValidateRequest(request, []string{root}); err == nil {
		t.Fatal("restore without checksum was accepted")
	}
	request.ExpectedSHA256 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := ValidateRequest(request, []string{root}); err != nil {
		t.Fatalf("valid restore rejected: %v", err)
	}
}
