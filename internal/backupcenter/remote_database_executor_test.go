package backupcenter

import (
	"errors"
	"os"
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

func TestPrivateDatabaseStagePathIsOwnedAndBounded(t *testing.T) {
	id := "dc011462-158b-4680-ae69-a2f4012a250f"
	for _, home := range []string{"/home/ubuntu", "/root", "/home/user name"} {
		result, err := privateDatabaseStagePath(home, id)
		if err != nil || !ownedPrivateDatabaseStage(result) || !strings.HasPrefix(result, home+"/") {
			t.Fatalf("private stage rejected valid home %q", home)
		}
	}
	for _, home := range []string{"/", "relative", "/home/../etc", "/home/user\n", "/home/user/"} {
		if _, err := privateDatabaseStagePath(home, id); err == nil {
			t.Fatalf("unsafe home accepted %q", home)
		}
	}
	for _, name := range []string{"/home/ubuntu/database.sql", "/home/ubuntu/.server-panel-db-invalid/database.sql", "/home/ubuntu/.server-panel-db-" + id + "/user-file"} {
		if ownedPrivateDatabaseStage(name) {
			t.Fatalf("unowned cleanup path accepted %q", name)
		}
	}
}

type fakeStageRemover struct {
	fileErr, dirErr error
	files, dirs     int
}

func (f *fakeStageRemover) Remove(string) error          { f.files++; return f.fileErr }
func (f *fakeStageRemover) RemoveDirectory(string) error { f.dirs++; return f.dirErr }
func TestPrivateDatabaseStageCleanupSurfacesFailure(t *testing.T) {
	p, _ := privateDatabaseStagePath("/home/ubuntu", "dc011462-158b-4680-ae69-a2f4012a250f")
	denied := errors.New("denied")
	for _, f := range []*fakeStageRemover{{fileErr: denied}, {dirErr: denied}, {fileErr: denied, dirErr: denied}} {
		if err := cleanupDatabaseStage(f, p); !errors.Is(err, denied) || f.files != 1 || f.dirs != 1 {
			t.Fatal("cleanup failure swallowed or skipped")
		}
	}
	gone := &fakeStageRemover{fileErr: os.ErrNotExist, dirErr: os.ErrNotExist}
	if err := cleanupDatabaseStage(gone, p); err != nil {
		t.Fatal("already absent stage not idempotent")
	}
	unowned := &fakeStageRemover{}
	if err := cleanupDatabaseStage(unowned, "/var/lib/server-panel/data/backups/v88-backup.sql"); err != nil || unowned.dirs != 0 {
		t.Fatal("cleanup removed unowned directory")
	}
}
