package postgres

import (
	"os"
	"strings"
	"testing"
)

func TestBackupArgumentsNeverContainDSN(t *testing.T) {
	args, err := BuildDumpArgs(BackupOptions{Output: "panel.dump"})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if strings.Contains(joined, "postgresql://") || strings.Contains(joined, "PGPASSWORD") {
		t.Fatalf("secret-bearing args=%q", joined)
	}
}

func TestFilteredPGEnvironmentRemovesInheritedCredentials(t *testing.T) {
	for _, item := range filteredPGEnvironment() {
		if strings.HasPrefix(item, "PGPASSWORD=") || strings.HasPrefix(item, "PANEL_DATABASE_URL=") {
			t.Fatalf("inherited credential leaked to pg command: %q", item)
		}
	}
}

func TestComputeAndVerifyBackupMetadata(t *testing.T) {
	path := t.TempDir() + string(os.PathSeparator) + "panel.dump"
	if err := os.WriteFile(path, []byte("fixture-backup"), 0600); err != nil {
		t.Fatal(err)
	}
	metadata, err := ComputeBackupMetadata(path, CurrentSchemaVersion)
	if err != nil {
		t.Fatal(err)
	}
	if metadata.Size == 0 || metadata.SHA256 == "" || metadata.SchemaVersion != CurrentSchemaVersion {
		t.Fatalf("metadata=%+v", metadata)
	}
	if err := VerifyBackup(path, metadata.SHA256, metadata.Size); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBackup(path, "deadbeef", metadata.Size); err == nil {
		t.Fatal("checksum mismatch accepted")
	}
}
