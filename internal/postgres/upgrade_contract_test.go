package postgres

import (
	"os"
	"strings"
	"testing"
)

func TestReleaseUpgradeMigratesBeforeStartingAndRestoresBackupBeforeRollback(t *testing.T) {
	body, err := os.ReadFile("../../deploy/upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(body)
	backup := strings.Index(script, "--backup-output \"$BACKUP_DIR/server-panel.postgres.dump\"")
	phaseIndex := strings.Index(script, "# --- 3. switch + restart")
	if phaseIndex < 0 {
		t.Fatal("release switch phase is missing")
	}
	phase := script[phaseIndex:]
	stop := strings.Index(phase, "systemctl stop server-panel.service")
	migrate := strings.Index(phase, "--schema \"$REL_DIR/internal/migration/postgres_schema.sql\"")
	executorInstall := strings.Index(phase, "\"$REL_DIR/deploy/agent/install-vm-executor.sh\" \"$REL_DIR/server-panel-vm-executor\"")
	executorRestart := strings.Index(phase, "systemctl restart \"$VM_EXECUTOR_SERVICE\"")
	start := strings.Index(phase, "systemctl start server-panel.service")
	rollback := strings.Index(script, "rollback_release() {")
	restore := strings.Index(script, "--restore-input \"$BACKUP_DIR/server-panel.postgres.dump\"")
	if backup < 0 || stop < 0 || migrate < 0 || executorInstall < 0 || executorRestart < 0 || start < 0 || rollback < 0 || restore < 0 {
		t.Fatalf("upgrade script must back up PostgreSQL, apply the candidate schema, prepare the active VM executor before Panel startup, and restore the snapshot on rollback: backup=%d stop=%d migrate=%d executorInstall=%d executorRestart=%d start=%d rollback=%d restore=%d", backup, stop, migrate, executorInstall, executorRestart, start, rollback, restore)
	}
	if !(backup < phaseIndex && stop < migrate && migrate < executorInstall && executorInstall < executorRestart && executorRestart < start) {
		t.Fatalf("PostgreSQL backup, service stop, schema migration, VM storage preparation and candidate startup are out of order: backup=%d phase=%d stop=%d migrate=%d executorInstall=%d executorRestart=%d start=%d", backup, phaseIndex, stop, migrate, executorInstall, executorRestart, start)
	}
	rollbackBody := script[rollback:]
	restoreInRollback := strings.Index(rollbackBody, "--restore-input \"$BACKUP_DIR/server-panel.postgres.dump\"")
	startInRollback := strings.Index(rollbackBody, "systemctl start server-panel.service")
	if restoreInRollback < 0 || startInRollback < 0 || restoreInRollback > startInRollback {
		t.Fatalf("rollback must restore the PostgreSQL snapshot before restarting the previous Panel: restore=%d start=%d", restoreInRollback, startInRollback)
	}
	if !strings.Contains(script, `install -m 755 "$VM_NAT_CONFIG" "$STAGE_DIR/deploy/vm/configure-nat-forwarding.sh"`) {
		t.Fatal("release stage must include the NAT helper required by the VM executor installer")
	}
}

func TestReleaseUpgradePrefersVersionedPostgresClientBundleBeforePathFallback(t *testing.T) {
	body, err := os.ReadFile("../../deploy/upgrade.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(body)
	versionedPaths := strings.Index(script, "/usr/pgsql-*/bin /usr/lib/postgresql/*/bin /opt/rh/rh-postgresql*/root/usr/bin")
	selection := strings.Index(script, "sort -Vr")
	dump := strings.Index(script, "$candidate/pg_dump")
	restore := strings.Index(script, "$candidate/pg_restore")
	psql := strings.Index(script, "$candidate/psql")
	fallback := strings.Index(script, "command -v pg_dump")
	if versionedPaths < 0 || dump < versionedPaths || restore < versionedPaths || psql < versionedPaths || selection < dump || selection < restore || selection < psql || fallback < selection {
		t.Fatalf("upgrade must scan complete versioned PostgreSQL tool directories before PATH fallback: paths=%d dump=%d restore=%d psql=%d sort=%d fallback=%d", versionedPaths, dump, restore, psql, selection, fallback)
	}
	if !strings.Contains(script, "/opt/rh/rh-postgresql*/root/usr/bin") {
		t.Fatal("upgrade must discover PostgreSQL clients installed by the RHEL Software Collections package layout")
	}
	librarySetup := strings.Index(script, `LD_LIBRARY_PATH="$PG_VERSIONED_LIB_DIR${LD_LIBRARY_PATH:+:$LD_LIBRARY_PATH}"`)
	backup := strings.Index(script, `PANEL_DATABASE_URL="$DATABASE_URL" "$PANEL_MIGRATE_BIN" --timeout=10m --backup-output`)
	if librarySetup < 0 || backup < librarySetup || !strings.Contains(script, `PG_VERSIONED_LIB_DIR=${PG_VERSIONED_BIN_DIR%/bin}/lib64`) {
		t.Fatalf("SCL PostgreSQL library path must be exported before the protected database backup: library=%d backup=%d", librarySetup, backup)
	}
}
