package migration

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestV3MigrationBacksUpSourceAndImportsCoreRecordsIdempotently(t *testing.T) {
	directory := t.TempDir()
	sourcePath := filepath.Join(directory, "panel.db")
	targetPath := filepath.Join(directory, "v4-panel.db")
	source, err := sql.Open("sqlite", sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT, role TEXT, password_salt TEXT, password_hash TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT);
CREATE TABLE credentials (id TEXT PRIMARY KEY, name TEXT, type TEXT, username TEXT, encrypted_password TEXT, encrypted_private_key TEXT, encryption_version INTEGER, created_at TEXT, updated_at TEXT);
CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT, address TEXT, ssh_port INTEGER, rdp_port INTEGER, os TEXT, environment TEXT, monitor_type TEXT, connection_mode TEXT, credential_id TEXT, enabled INTEGER, created_at TEXT, updated_at TEXT, migration_source_id TEXT);
CREATE TABLE user_host_access (user_id TEXT, host_id TEXT, created_at TEXT);`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = source.Exec(`INSERT INTO users VALUES ('u1','member','member','salt','hash',1,'2026-01-01','2026-01-01');
INSERT INTO credentials VALUES ('c1','root ssh','ssh','root','{}',NULL,1,'2026-01-01','2026-01-01');
INSERT INTO hosts VALUES ('h1','demo','192.168.64.125',22,3389,'linux','vmware','auto','direct','c1',1,'2026-01-01','2026-01-01',NULL);
INSERT INTO user_host_access VALUES ('u1','h1','2026-01-01');`)
	if err != nil {
		t.Fatal(err)
	}
	_ = source.Close()

	service, err := Open(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	result, err := service.MigrateV3(context.Background(), sourcePath)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Migrated || result.Users != 1 || result.Hosts != 1 || result.BackupPath == "" {
		t.Fatalf("migration result = %#v", result)
	}
	if filepath.Dir(result.BackupPath) == filepath.Dir(sourcePath) {
		t.Fatalf("migration snapshot must remain in the V4 workspace: %q", result.BackupPath)
	}
	if _, err = os.Stat(sourcePath + ".bak-v4"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("V3 source must not receive a migration backup: %v", err)
	}
	again, err := service.MigrateV3(context.Background(), sourcePath)
	if err != nil || again.Migrated {
		t.Fatalf("second migration = %#v, %v", again, err)
	}
}

func TestSQLiteSchemaUpgradePreservesLegacyCredentialsAsAdminOwned(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy-credentials.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE, role TEXT NOT NULL, password_salt TEXT NOT NULL, password_hash TEXT NOT NULL, enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE credentials (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, username TEXT NOT NULL, encrypted_password TEXT, encrypted_private_key TEXT, encryption_version INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
INSERT INTO credentials VALUES ('legacy','legacy','ssh','root',NULL,'ciphertext',2,'2026-01-01','2026-01-01');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	service, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var owner sql.NullString
	var privateKey string
	if err := service.Database().QueryRow(`SELECT owner_id, encrypted_private_key FROM credentials WHERE id='legacy'`).Scan(&owner, &privateKey); err != nil {
		t.Fatal(err)
	}
	if owner.Valid || privateKey != "ciphertext" {
		t.Fatalf("legacy credential changed during owner migration: owner=%#v keyPreserved=%t", owner, privateKey == "ciphertext")
	}
	var version int
	if err := service.Database().QueryRow(`SELECT MAX(version) FROM schema_version`).Scan(&version); err != nil || version != CurrentSchemaVersion {
		t.Fatalf("SQLite schema version=%d err=%v want=%d", version, err, CurrentSchemaVersion)
	}
}

func TestSchemaIncludesSecretFreeAuditEvents(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v4-panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var table string
	if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='audit_events'`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	if table != "audit_events" {
		t.Fatalf("audit table = %q", table)
	}
	var outcomeSQL string
	if err := service.Database().QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='audit_events'`).Scan(&outcomeSQL); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(outcomeSQL, "outcome IN ('success', 'failed')") {
		t.Fatalf("audit outcome constraint missing: %s", outcomeSQL)
	}
	for _, name := range []string{"alert_rules", "alert_instances", "alert_events"} {
		if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&table); err != nil || table != name {
			t.Fatalf("alert table %q missing: %v", name, err)
		}
	}
}

func TestSchemaIncludesV11Phase2MemoryCatalogAndTaskStages(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v11-phase2.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, name := range []string{"ai_memory_entries", "ai_tool_runs", "ai_execution_plans", "software_catalog_items", "software_catalog_versions", "software_dependencies", "software_artifacts", "software_mirrors", "software_blueprints", "task_stages"} {
		var table string
		if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&table); err != nil || table != name {
			t.Fatalf("V1.1 phase2 table %q missing: %v", name, err)
		}
	}
	var version int
	if err := service.Database().QueryRow(`SELECT version FROM schema_version ORDER BY applied_at DESC LIMIT 1`).Scan(&version); err != nil || version != CurrentSchemaVersion {
		t.Fatalf("phase2 schema version=%d err=%v want=%d", version, err, CurrentSchemaVersion)
	}
}

func TestSchemaIncludesExtensibleHostInventory(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v4-panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var table string
	if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='host_inventory'`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	if table != "host_inventory" {
		t.Fatalf("inventory table = %q", table)
	}
	var index string
	if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='index' AND name='host_inventory_host_category'`).Scan(&index); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaIncludesV6GroupsTagsAndPlugins(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v6.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, name := range []string{"host_groups", "host_tags", "host_group_bindings", "host_tag_bindings", "plugins", "automation_workflows", "automation_runs"} {
		var table string
		if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&table); err != nil || table != name {
			t.Fatalf("V6 table %q missing: %v", name, err)
		}
	}
}

func TestSchemaIncludesV41ProductizationStores(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v4-panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, name := range []string{"tasks", "task_logs", "system_logs", "health_checks", "backups", "licenses"} {
		var table string
		if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&table); err != nil || table != name {
			t.Fatalf("V4.1 table %q missing: %v", name, err)
		}
	}
	for _, column := range []string{"edition", "features"} {
		var found string
		if err := service.Database().QueryRow(`SELECT name FROM pragma_table_info('licenses') WHERE name=?`, column).Scan(&found); err != nil || found != column {
			t.Fatalf("license column %q missing: %v", column, err)
		}
	}
}

func TestSchemaVersionIsExplicitAndCurrent(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "schema-version.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var version int
	if err := service.Database().QueryRow(`SELECT version FROM schema_version`).Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != CurrentSchemaVersion {
		t.Fatalf("schema version=%d want=%d", version, CurrentSchemaVersion)
	}
}

func TestSchema14FixtureUpgradesNotificationStateIdempotently(t *testing.T) {
	path := filepath.Join(t.TempDir(), "schema14.db")
	service, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Database().Exec(`INSERT INTO users (id,username,role,password_salt,password_hash,enabled,created_at,updated_at) VALUES ('schema14-user','schema14','admin','salt','hash',1,'2026-01-01','2026-01-01'); UPDATE schema_version SET version=14; DROP TABLE notification_read_state;`); err != nil {
		service.Close()
		t.Fatal(err)
	}
	if err := service.Close(); err != nil {
		t.Fatal(err)
	}
	service, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var version int
	if err := service.Database().QueryRow(`SELECT version FROM schema_version ORDER BY applied_at DESC LIMIT 1`).Scan(&version); err != nil || version != CurrentSchemaVersion {
		t.Fatalf("upgraded schema=%d err=%v", version, err)
	}
	var user string
	if err := service.Database().QueryRow(`SELECT username FROM users WHERE id='schema14-user'`).Scan(&user); err != nil || user != "schema14" {
		t.Fatalf("existing user lost: %q err=%v", user, err)
	}
	var integrity string
	if err := service.Database().QueryRow(`PRAGMA integrity_check`).Scan(&integrity); err != nil || integrity != "ok" {
		t.Fatalf("integrity=%q err=%v", integrity, err)
	}
	var foreignKeys int
	if err := service.Database().QueryRow(`SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&foreignKeys); err != nil || foreignKeys != 0 {
		t.Fatalf("foreign key violations=%d err=%v", foreignKeys, err)
	}
}

func TestOpenRejectsNewerSchemaInsteadOfRewritingIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "newer-schema.db")
	database, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = database.Exec(`CREATE TABLE schema_version (version INTEGER NOT NULL, applied_at TEXT NOT NULL); INSERT INTO schema_version VALUES (999, 'future');`); err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err = database.Close(); err != nil {
		t.Fatal(err)
	}
	service, err := Open(path)
	if err == nil {
		service.Close()
		t.Fatal("future schema was accepted")
	}
	database, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	var version int
	if err = database.QueryRow(`SELECT version FROM schema_version`).Scan(&version); err != nil || version != 999 {
		t.Fatalf("future schema was rewritten: version=%d err=%v", version, err)
	}
}

func TestSchemaIncludesDockerCenterStoresAndTaskSource(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v4-panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	for _, name := range []string{"docker_hosts", "docker_containers", "docker_images"} {
		var table string
		if err := service.Database().QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&table); err != nil || table != name {
			t.Fatalf("Docker table %q missing: %v", name, err)
		}
	}
	var accessModeColumn string
	if err := service.Database().QueryRow(`SELECT name FROM pragma_table_info('docker_hosts') WHERE name='access_mode'`).Scan(&accessModeColumn); err != nil || accessModeColumn != "access_mode" {
		t.Fatalf("Docker access mode column missing: %v", err)
	}
	var taskSQL string
	if err := service.Database().QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='tasks'`).Scan(&taskSQL); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(taskSQL, "'docker'") {
		t.Fatalf("Docker task source missing: %s", taskSQL)
	}
}

func TestDockerTaskSourceUpgradePreservesExistingTasksAndLogs(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "legacy-v41.db")
	database, err := sql.Open("sqlite", databasePath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = database.Exec(`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT NOT NULL, role TEXT NOT NULL, password_salt TEXT NOT NULL, password_hash TEXT NOT NULL, enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE hosts (id TEXT PRIMARY KEY, name TEXT NOT NULL, address TEXT NOT NULL, ssh_port INTEGER NOT NULL, rdp_port INTEGER NOT NULL, os TEXT NOT NULL, environment TEXT NOT NULL, monitor_type TEXT NOT NULL, connection_mode TEXT NOT NULL, credential_id TEXT, enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, migration_source_id TEXT);
CREATE TABLE tasks (id TEXT PRIMARY KEY, user_id TEXT NOT NULL, source TEXT NOT NULL CHECK (source IN ('transfer','software','operations','batch')), source_id TEXT NOT NULL DEFAULT '', host_id TEXT NOT NULL DEFAULT '', name TEXT NOT NULL, status TEXT NOT NULL CHECK (status IN ('queued','running','paused','success','failed','cancelled')), progress INTEGER NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 100), attempt INTEGER NOT NULL DEFAULT 1, retry_of TEXT NOT NULL DEFAULT '', cancel_requested INTEGER NOT NULL DEFAULT 0, message TEXT NOT NULL DEFAULT '', error_message TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, started_at TEXT, finished_at TEXT);
CREATE TABLE task_logs (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL, sequence INTEGER NOT NULL, stream TEXT NOT NULL, message TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(task_id, sequence));
INSERT INTO users VALUES ('u1','member','member','salt','hash',1,'2026-08-22','2026-08-22');
INSERT INTO tasks VALUES ('task-1','u1','operations','op-1','host-1','legacy task','failed',0,1,'','0','legacy message','legacy error','2026-08-22','2026-08-22',NULL,'2026-08-22');
INSERT INTO task_logs (task_id,sequence,stream,message,created_at) VALUES ('task-1',1,'stderr','legacy log','2026-08-22');`)
	if err != nil {
		database.Close()
		t.Fatal(err)
	}
	if err := database.Close(); err != nil {
		t.Fatal(err)
	}
	service, err := Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	var name, message string
	if err := service.Database().QueryRow(`SELECT name,message FROM tasks WHERE id='task-1'`).Scan(&name, &message); err != nil || name != "legacy task" || message != "legacy message" {
		t.Fatalf("migrated task = %q %q err=%v", name, message, err)
	}
	var logMessage string
	if err := service.Database().QueryRow(`SELECT message FROM task_logs WHERE task_id='task-1' AND sequence=1`).Scan(&logMessage); err != nil || logMessage != "legacy log" {
		t.Fatalf("migrated task log = %q err=%v", logMessage, err)
	}
	var taskSQL string
	if err := service.Database().QueryRow(`SELECT sql FROM sqlite_master WHERE type='table' AND name='tasks'`).Scan(&taskSQL); err != nil || !strings.Contains(taskSQL, "'docker'") || !strings.Contains(taskSQL, "'database'") {
		t.Fatalf("upgraded task constraint = %s err=%v", taskSQL, err)
	}
}

func TestOpenConfiguresConcurrentSQLiteAccessAndBusyTimeout(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v4-panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	if stats := service.Database().Stats(); stats.MaxOpenConnections != 0 {
		t.Fatalf("max open connections = %d, want unlimited", stats.MaxOpenConnections)
	}
	rows, err := service.Database().Query("SELECT 1 UNION ALL SELECT 2")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var value int
	if err := service.Database().QueryRowContext(ctx, "SELECT 3").Scan(&value); err != nil || value != 3 {
		t.Fatalf("independent read while a cursor is open = %d, %v", value, err)
	}
	var timeout int
	if err := service.Database().QueryRow("PRAGMA busy_timeout").Scan(&timeout); err != nil {
		t.Fatal(err)
	}
	if timeout != 5000 {
		t.Fatalf("busy timeout = %d, want 5000", timeout)
	}
	var journal string
	if err := service.Database().QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if strings.ToLower(journal) != "wal" {
		t.Fatalf("journal mode = %q, want wal", journal)
	}
}

func TestOpenWaitsForAConcurrentSQLiteWriter(t *testing.T) {
	service, err := Open(filepath.Join(t.TempDir(), "v4-panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	writer, err := service.Database().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	if _, err := writer.ExecContext(ctx, "INSERT INTO settings (key,value,updated_at) VALUES ('first','value','2026-08-18T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() {
		_, writeErr := service.Database().ExecContext(ctx, "INSERT INTO settings (key,value,updated_at) VALUES ('second','value','2026-08-18T00:00:00Z')")
		result <- writeErr
	}()
	deadline := time.Now().Add(time.Second)
	for service.Database().Stats().InUse < 2 && time.Now().Before(deadline) {
		runtime.Gosched()
	}
	if service.Database().Stats().InUse < 2 {
		t.Fatal("concurrent writer did not acquire a database connection")
	}
	select {
	case err := <-result:
		t.Fatalf("concurrent write completed while the lock was held: %v", err)
	default:
	}
	if _, err := writer.ExecContext(ctx, "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatalf("concurrent write should wait for the lock: %v", err)
	}
}
