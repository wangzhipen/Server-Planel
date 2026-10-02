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
	start := strings.Index(phase, "systemctl start server-panel.service")
	rollback := strings.Index(script, "rollback_release() {")
	restore := strings.Index(script, "--restore-input \"$BACKUP_DIR/server-panel.postgres.dump\"")
	if backup < 0 || stop < 0 || migrate < 0 || start < 0 || rollback < 0 || restore < 0 {
		t.Fatalf("upgrade script must back up PostgreSQL, apply the candidate schema, and restore the snapshot on rollback: backup=%d stop=%d migrate=%d start=%d rollback=%d restore=%d", backup, stop, migrate, start, rollback, restore)
	}
	if !(backup < phaseIndex && stop < migrate && migrate < start) {
		t.Fatalf("PostgreSQL backup, service stop, schema migration and candidate startup are out of order: backup=%d phase=%d stop=%d migrate=%d start=%d", backup, phaseIndex, stop, migrate, start)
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
