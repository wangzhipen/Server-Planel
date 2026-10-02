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
		name, _, _ := strings.Cut(item, "=")
		if strings.HasPrefix(strings.ToUpper(name), "PG") || strings.HasPrefix(strings.ToUpper(name), "PANEL_DATABASE_URL") {
			t.Fatalf("inherited credential leaked to pg command: %q", item)
		}
	}
}

func TestPostgresEnvironmentPassesDatabaseNameWithoutUsingDSNAsArgument(t *testing.T) {
	environment, err := pgEnvFromDSN("postgresql://panel_user:s3cret%40key@127.0.0.1:5432/server_panel?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(environment, "\n")
	if !strings.Contains(joined, "PGDATABASE=server_panel") || !strings.Contains(joined, "PGPASSWORD=s3cret@key") {
		t.Fatalf("parsed PostgreSQL environment missing database or password fields")
	}
	if strings.Contains(joined, "postgresql://") {
		t.Fatal("raw PostgreSQL DSN was forwarded to a child process")
	}
}

func TestSnapshotRestoreResetsForeignKeysWithinPSQLTransaction(t *testing.T) {
	for _, expected := range []string{
		"c.contype = 'f'",
		"n.nspname NOT LIKE 'pg_%'",
		"ALTER TABLE %I.%I DROP CONSTRAINT %I",
	} {
		if !strings.Contains(restoreForeignKeyResetSQL, expected) {
			t.Fatalf("snapshot rollback contract missing %q", expected)
		}
	}
	if !strings.Contains(strings.Join(restorePSQLArgs("server_panel"), " "), "--single-transaction") {
		t.Fatal("snapshot restore must run in a single PostgreSQL transaction")
	}
	if !strings.Contains(strings.Join(restorePSQLArgs("server_panel"), " "), "--set=ON_ERROR_STOP=1") {
		t.Fatal("snapshot restore must stop on the first SQL error")
	}
	pgArgs := strings.Join(restorePGArgs("panel.dump"), " ")
	if strings.Contains(pgArgs, "postgresql://") {
		t.Fatal("snapshot path arguments must not contain database credentials")
	}
	if !strings.Contains(pgArgs, "--file=-") {
		t.Fatal("pg_restore must stream generated SQL to standard output")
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
