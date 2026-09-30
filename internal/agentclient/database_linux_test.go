//go:build linux

package agentclient

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestDatabaseArgsSupportPostgresDumpAndRestore(t *testing.T) {
	backup := databaseArgs(protocol.DatabaseRequest{Action: "backup", Engine: "postgresql", Port: 5432, AdminUsername: "postgres", Database: "panel_test", BackupPath: "/var/lib/server-panel/data/backups/panel.sql"})
	if len(backup) == 0 || backup[0] != "pg_dump" || !strings.Contains(strings.Join(backup, " "), "--format=p") {
		t.Fatalf("postgres backup args=%v", backup)
	}
	restore := databaseArgs(protocol.DatabaseRequest{Action: "restore", Engine: "postgresql", Port: 5432, AdminUsername: "postgres", Database: "panel_test", RestoreDatabase: "panel_restore", BackupPath: "/var/lib/server-panel/data/backups/panel.sql"})
	if len(restore) == 0 || restore[0] != "psql" || !strings.Contains(strings.Join(restore, " "), "--no-psqlrc") || !strings.Contains(strings.Join(restore, " "), "--set=ON_ERROR_STOP=1") || !strings.Contains(strings.Join(restore, " "), "--single-transaction") || !strings.Contains(strings.Join(restore, " "), "--file=/var/lib/server-panel/data/backups/panel.sql") {
		t.Fatalf("postgres restore args=%v", restore)
	}
}

func TestPostgresReadActionsSelectPsqlExecutable(t *testing.T) {
	for _, action := range []string{"status", "size", "list_databases"} {
		args := databaseArgs(protocol.DatabaseRequest{Action: action, Engine: "postgresql", Port: 5432, AdminUsername: "postgres", Database: "panel_test"})
		if len(args) < 2 || args[0] != "psql" || args[1] != "--no-password" {
			t.Errorf("postgres %s args=%v", action, args)
		}
	}
}
