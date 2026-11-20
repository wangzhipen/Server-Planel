// Package migration imports V3 SQLite records into an isolated V4 database without mutating V3.
package migration

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const migrationName = "v3-core-to-v4"

// CurrentSchemaVersion is the SQLite fixture/migration schema contract. It
// advances only when an explicit compatible migration is added.
const CurrentSchemaVersion = 28

type Result struct {
	Migrated                               bool
	BackupPath                             string
	Users, Credentials, Hosts, Assignments int
}
type Service struct {
	database     *sql.DB
	snapshotRoot string
}

func Open(path string) (*Service, error) {
	if path == "" {
		return nil, errors.New("v4 database path is required")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	// SQLite permits only one writer. WAL and a bounded busy wait let competing
	// writers queue briefly without serializing every read through one shared
	// database connection.
	database, err := sql.Open("sqlite", filepath.ToSlash(path)+"?_pragma=foreign_keys(1)&_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, err
	}
	service := &Service{database: database, snapshotRoot: filepath.Join(filepath.Dir(path), "migration-snapshots")}
	if err = service.applySchema(context.Background()); err != nil {
		database.Close()
		return nil, err
	}
	return service, nil
}
func (s *Service) Close() error { return s.database.Close() }

// Database is exposed only to the composition root for V4 adapter wiring.
func (s *Service) Database() *sql.DB { return s.database }
func (s *Service) applySchema(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, `PRAGMA foreign_keys = ON;
CREATE TABLE IF NOT EXISTS v4_schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS schema_version (version INTEGER NOT NULL, applied_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS v4_data_migrations (name TEXT PRIMARY KEY, source_path TEXT NOT NULL, applied_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS users (id TEXT PRIMARY KEY, username TEXT NOT NULL UNIQUE COLLATE NOCASE, role TEXT NOT NULL, password_salt TEXT NOT NULL, password_hash TEXT NOT NULL, enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS credentials (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, username TEXT NOT NULL, encrypted_password TEXT, encrypted_private_key TEXT, encryption_version INTEGER NOT NULL, owner_id TEXT REFERENCES users(id) ON DELETE RESTRICT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS hosts (id TEXT PRIMARY KEY, name TEXT NOT NULL, address TEXT NOT NULL, ssh_port INTEGER NOT NULL, rdp_port INTEGER NOT NULL, os TEXT NOT NULL, environment TEXT NOT NULL, monitor_type TEXT NOT NULL, connection_mode TEXT NOT NULL, credential_id TEXT, enabled INTEGER NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, migration_source_id TEXT);
CREATE TABLE IF NOT EXISTS host_groups (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, description TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS host_group_bindings (host_id TEXT PRIMARY KEY, group_id TEXT NOT NULL, updated_at TEXT NOT NULL, FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE, FOREIGN KEY (group_id) REFERENCES host_groups(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS host_group_bindings_group ON host_group_bindings(group_id);
CREATE TABLE IF NOT EXISTS host_tags (id TEXT PRIMARY KEY, name TEXT NOT NULL UNIQUE COLLATE NOCASE, color TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS host_tag_bindings (host_id TEXT NOT NULL, tag_id TEXT NOT NULL, updated_at TEXT NOT NULL, PRIMARY KEY(host_id, tag_id), FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE, FOREIGN KEY (tag_id) REFERENCES host_tags(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS host_tag_bindings_tag ON host_tag_bindings(tag_id);
CREATE TABLE IF NOT EXISTS host_inventory (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, category TEXT NOT NULL, key TEXT NOT NULL, value TEXT NOT NULL, updated_at TEXT NOT NULL, UNIQUE(host_id, category, key), FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS host_inventory_host_category ON host_inventory(host_id, category, key);
CREATE TABLE IF NOT EXISTS docker_hosts (id TEXT PRIMARY KEY, host_id TEXT NOT NULL UNIQUE, docker_version TEXT NOT NULL DEFAULT '', compose_version TEXT NOT NULL DEFAULT '', access_mode TEXT NOT NULL DEFAULT '', installed INTEGER NOT NULL DEFAULT 0, running INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL, updated_at TEXT NOT NULL, FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS docker_hosts_status ON docker_hosts(status, updated_at DESC);
CREATE TABLE IF NOT EXISTS docker_containers (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, container_id TEXT NOT NULL, name TEXT NOT NULL, image TEXT NOT NULL, status TEXT NOT NULL, ports TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, UNIQUE(host_id, container_id), FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS docker_containers_host_name ON docker_containers(host_id, name);
CREATE TABLE IF NOT EXISTS docker_images (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, image_id TEXT NOT NULL, repository TEXT NOT NULL, tag TEXT NOT NULL, size TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, UNIQUE(host_id, image_id), FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE);
CREATE INDEX IF NOT EXISTS docker_images_host_repository ON docker_images(host_id, repository, tag);
CREATE TABLE IF NOT EXISTS user_host_access (user_id TEXT NOT NULL, host_id TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (user_id, host_id), FOREIGN KEY (user_id) REFERENCES users(id), FOREIGN KEY (host_id) REFERENCES hosts(id));
CREATE TABLE IF NOT EXISTS sessions (token_hash TEXT PRIMARY KEY, user_id TEXT NOT NULL, selected_host_id TEXT, expires_at TEXT NOT NULL, created_at TEXT NOT NULL, FOREIGN KEY (user_id) REFERENCES users(id));`)
	if err != nil {
		return err
	}
	if err = s.ensureCredentialOwnerSchema(ctx); err != nil {
		return err
	}
	var existingVersion sql.NullInt64
	if queryErr := s.database.QueryRowContext(ctx, `SELECT version FROM schema_version ORDER BY applied_at DESC LIMIT 1`).Scan(&existingVersion); queryErr != nil && !errors.Is(queryErr, sql.ErrNoRows) {
		return queryErr
	}
	if existingVersion.Valid && existingVersion.Int64 > CurrentSchemaVersion {
		return fmt.Errorf("database schema version %d is newer than supported version %d", existingVersion.Int64, CurrentSchemaVersion)
	}
	if err = s.ensureDockerAccessMode(ctx); err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS monitoring_samples (host_id TEXT NOT NULL, captured_at INTEGER NOT NULL, cpu_usage REAL NOT NULL, memory_usage REAL NOT NULL, disk_usage REAL NOT NULL, disk_io_read REAL NOT NULL, disk_io_write REAL NOT NULL, network_receive REAL NOT NULL, network_transmit REAL NOT NULL, load_one REAL NOT NULL, process_count INTEGER NOT NULL, PRIMARY KEY (host_id, captured_at));
CREATE INDEX IF NOT EXISTS monitoring_samples_host_captured_at ON monitoring_samples(host_id, captured_at);
CREATE TABLE IF NOT EXISTS monitoring_settings (id INTEGER PRIMARY KEY CHECK (id=1), enabled INTEGER NOT NULL DEFAULT 0, retention_days INTEGER NOT NULL DEFAULT 15, prometheus_url TEXT NOT NULL DEFAULT '', grafana_enabled INTEGER NOT NULL DEFAULT 0, grafana_url TEXT NOT NULL DEFAULT '', collection_mode TEXT NOT NULL DEFAULT 'agent', updated_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS monitoring_components (host_id TEXT NOT NULL, component TEXT NOT NULL, state TEXT NOT NULL, task_id TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL, PRIMARY KEY (host_id, component), FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS monitoring_targets (host_id TEXT PRIMARY KEY, endpoint TEXT NOT NULL, collection_mode TEXT NOT NULL, managed INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL, FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE);
CREATE TABLE IF NOT EXISTS monitoring_artifacts (id TEXT PRIMARY KEY, component TEXT NOT NULL, os TEXT NOT NULL, architecture TEXT NOT NULL, filename TEXT NOT NULL, sha256 TEXT NOT NULL, cache_path TEXT NOT NULL, source_region TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS monitoring_components_state ON monitoring_components(state, updated_at DESC);
CREATE INDEX IF NOT EXISTS monitoring_artifacts_component ON monitoring_artifacts(component, os, architecture);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS agents (agent_id TEXT PRIMARY KEY, host_id TEXT NOT NULL UNIQUE, credential_hash TEXT, registration_hash TEXT, registration_expires_at TEXT, registration_used_at TEXT, version TEXT NOT NULL DEFAULT '', last_heartbeat_at TEXT, status TEXT NOT NULL DEFAULT 'waiting_registration', identity_json TEXT, latest_sample_json TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL, FOREIGN KEY (host_id) REFERENCES hosts(id));
CREATE INDEX IF NOT EXISTS agents_last_heartbeat ON agents(last_heartbeat_at);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS agent_enrollments (
token_hash TEXT PRIMARY KEY,
expires_at TEXT NOT NULL,
used_at TEXT,
created_by TEXT NOT NULL,
created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS agent_enrollments_expiry ON agent_enrollments(expires_at);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS agent_assets (
agent_id TEXT PRIMARY KEY,
machine_id TEXT NOT NULL UNIQUE,
reported_ips_json TEXT NOT NULL DEFAULT '[]',
observed_remote_ip TEXT NOT NULL DEFAULT '',
updated_at TEXT NOT NULL,
FOREIGN KEY (agent_id) REFERENCES agents(agent_id)
);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS transfer_tasks (
id TEXT PRIMARY KEY, user_id TEXT NOT NULL, source_type TEXT NOT NULL, source_host_id TEXT,
source_path TEXT NOT NULL, destination_type TEXT NOT NULL, destination_host_id TEXT,
destination_path TEXT NOT NULL, size INTEGER NOT NULL DEFAULT 0, transferred INTEGER NOT NULL DEFAULT 0,
checksum TEXT NOT NULL DEFAULT '', status TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS transfer_tasks_user_updated ON transfer_tasks(user_id, updated_at);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS audit_events (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	username TEXT NOT NULL,
	role TEXT NOT NULL,
	action TEXT NOT NULL,
	host_id TEXT,
	target TEXT NOT NULL DEFAULT '',
	outcome TEXT NOT NULL CHECK (outcome IN ('success', 'failed')),
	message TEXT NOT NULL DEFAULT '',
	provider_id TEXT,
	model TEXT,
	started_at TEXT,
	completed_at TEXT,
	created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS audit_events_created ON audit_events(created_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_user_created ON audit_events(user_id, created_at DESC);
 CREATE INDEX IF NOT EXISTS audit_events_host_created ON audit_events(host_id, created_at DESC);`)
	if err != nil {
		return err
	}
	if err = s.ensureAuditMetadata(ctx); err != nil {
		return err
	}
	if err = s.ensureAuditChain(ctx); err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS software_tasks (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	host_id TEXT NOT NULL,
	host_name TEXT NOT NULL,
	host_address TEXT NOT NULL,
	operation TEXT NOT NULL CHECK (operation IN ('install', 'upgrade', 'repair', 'uninstall')),
	software TEXT NOT NULL,
	version TEXT NOT NULL,
	target_dir TEXT NOT NULL,
	status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'success', 'failed', 'cancelled')),
	phase TEXT NOT NULL,
	progress INTEGER NOT NULL DEFAULT 0,
	attempt INTEGER NOT NULL DEFAULT 0,
	cancel_requested INTEGER NOT NULL DEFAULT 0,
	exit_code INTEGER,
	error_code TEXT NOT NULL DEFAULT '',
	error_message TEXT NOT NULL DEFAULT '',
	message TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	started_at TEXT,
	finished_at TEXT,
	worker_heartbeat_at TEXT
);
CREATE INDEX IF NOT EXISTS software_tasks_user_created ON software_tasks(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS software_tasks_host_status ON software_tasks(host_id, status);
CREATE TABLE IF NOT EXISTS software_task_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id TEXT NOT NULL,
	event_type TEXT NOT NULL,
	message TEXT NOT NULL,
	created_at TEXT NOT NULL,
	FOREIGN KEY (task_id) REFERENCES software_tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS software_task_events_task_created ON software_task_events(task_id, created_at, id);
CREATE TABLE IF NOT EXISTS software_task_logs (
	task_id TEXT NOT NULL,
	sequence INTEGER NOT NULL,
	stream TEXT NOT NULL,
	message TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (task_id, sequence),
	FOREIGN KEY (task_id) REFERENCES software_tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS software_task_logs_task_sequence ON software_task_logs(task_id, sequence);`)
	if err != nil {
		return err
	}
	if err = s.ensureSoftwareTaskOperation(ctx); err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS system_logs (
 id TEXT PRIMARY KEY,
 source TEXT NOT NULL,
 level TEXT NOT NULL CHECK (level IN ('info','warn','error')),
 user_id TEXT,
 host_id TEXT,
 task_id TEXT,
 message TEXT NOT NULL,
 created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS system_logs_created ON system_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS system_logs_host_created ON system_logs(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS system_logs_source_created ON system_logs(source, created_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS health_checks (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 host_id TEXT NOT NULL,
 score INTEGER NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('normal','warning','critical')),
 items_json TEXT NOT NULL DEFAULT '[]',
 created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS health_checks_host_created ON health_checks(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS health_checks_user_created ON health_checks(user_id, created_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS backups (
 id TEXT PRIMARY KEY,
 kind TEXT NOT NULL CHECK (kind IN ('database','config','agent_config')),
 name TEXT NOT NULL,
 path TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 size INTEGER NOT NULL,
 created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS backups_created ON backups(created_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS database_backups (
 id TEXT PRIMARY KEY,
 host_id TEXT NOT NULL,
 engine TEXT NOT NULL CHECK (engine IN ('mysql','mariadb')),
 database_name TEXT NOT NULL,
 path TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS database_backups_host_created ON database_backups(host_id, created_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS licenses (
 id TEXT PRIMARY KEY,
 version TEXT NOT NULL,
 edition TEXT NOT NULL DEFAULT 'community',
 features TEXT NOT NULL DEFAULT '[]',
 expires_at TEXT NOT NULL,
 max_agents INTEGER NOT NULL,
 max_users INTEGER NOT NULL,
 issued_at TEXT NOT NULL
);`)
	if err != nil {
		return err
	}
	if err = s.ensureLicenseEdition(ctx); err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugins (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 version TEXT NOT NULL,
 author TEXT NOT NULL DEFAULT '',
 description TEXT NOT NULL DEFAULT '',
 dependencies TEXT NOT NULL DEFAULT '',
 source TEXT NOT NULL DEFAULT '',
 enabled INTEGER NOT NULL,
 built_in INTEGER NOT NULL,
 installed INTEGER NOT NULL DEFAULT 1,
 updated_at TEXT NOT NULL
);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS mcp_connectors (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 version TEXT NOT NULL,
 type TEXT NOT NULL,
 status TEXT NOT NULL,
 manifest TEXT NOT NULL,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS automation_workflows (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 trigger TEXT NOT NULL CHECK (trigger IN ('manual','schedule')),
 schedule TEXT NOT NULL DEFAULT '',
 actions TEXT NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS automation_runs (
 id TEXT PRIMARY KEY,
 workflow_id TEXT NOT NULL,
 user_id TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('queued','running','success','failed','cancelled')),
 message TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 finished_at TEXT,
 FOREIGN KEY (workflow_id) REFERENCES automation_workflows(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS automation_workflows_enabled ON automation_workflows(enabled);
CREATE INDEX IF NOT EXISTS automation_runs_workflow_created ON automation_runs(workflow_id,created_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS alert_rules (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	host_id TEXT NOT NULL,
	metric TEXT NOT NULL,
	operator TEXT NOT NULL,
	threshold REAL NOT NULL,
	severity TEXT NOT NULL CHECK (severity IN ('warning','critical')),
	duration_seconds INTEGER NOT NULL DEFAULT 0,
	recovery_duration_seconds INTEGER NOT NULL DEFAULT 0,
	cooldown_seconds INTEGER NOT NULL DEFAULT 0,
	channel_id TEXT,
	enabled INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS alert_rules_host_enabled ON alert_rules(host_id, enabled);
CREATE TABLE IF NOT EXISTS alert_instances (
	id TEXT PRIMARY KEY,
	rule_id TEXT NOT NULL,
	host_id TEXT NOT NULL,
	mount_point TEXT NOT NULL DEFAULT '',
	state TEXT NOT NULL CHECK (state IN ('pending','firing','resolved')),
	host_name_snapshot TEXT NOT NULL,
	host_address_snapshot TEXT NOT NULL,
	rule_name_snapshot TEXT NOT NULL,
	metric TEXT NOT NULL,
	operator TEXT NOT NULL,
	threshold REAL NOT NULL,
	severity TEXT NOT NULL,
	first_observed_at TEXT NOT NULL,
	fired_at TEXT,
	last_observed_at TEXT NOT NULL,
	normal_observed_at TEXT,
	resolved_at TEXT,
	resolved_reason TEXT,
	current_value REAL NOT NULL DEFAULT 0,
	peak_value REAL NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL,
	FOREIGN KEY (rule_id) REFERENCES alert_rules(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS alert_instances_state_host ON alert_instances(state, host_id);
CREATE UNIQUE INDEX IF NOT EXISTS alert_active_instance ON alert_instances(rule_id, host_id, mount_point) WHERE state IN ('pending','firing');
CREATE TABLE IF NOT EXISTS alert_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	alert_instance_id TEXT NOT NULL,
	event_type TEXT NOT NULL CHECK (event_type IN ('pending','firing','resolved')),
	message TEXT NOT NULL,
	occurred_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	FOREIGN KEY (alert_instance_id) REFERENCES alert_instances(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS alert_events_instance_occurred ON alert_events(alert_instance_id, occurred_at);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_conversations (
	 id TEXT PRIMARY KEY,
	 title TEXT NOT NULL,
	 user_id TEXT NOT NULL,
	 default_host_id TEXT NOT NULL DEFAULT '',
	 created_at TEXT NOT NULL,
	 updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ai_conversations_user_updated ON ai_conversations(user_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS ai_messages (
	 id TEXT PRIMARY KEY,
	 conversation_id TEXT NOT NULL,
	 role TEXT NOT NULL CHECK (role IN ('user','assistant','tool')),
	 content TEXT NOT NULL,
	 model TEXT NOT NULL DEFAULT '',
	 provider_id TEXT NOT NULL DEFAULT '',
	 host_id TEXT NOT NULL DEFAULT '',
	 context_type TEXT NOT NULL DEFAULT '',
	 created_at TEXT NOT NULL,
	 FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ai_messages_conversation_created ON ai_messages(conversation_id, created_at, id);
CREATE TABLE IF NOT EXISTS ai_usage_records (
	 id TEXT PRIMARY KEY,
	 conversation_id TEXT,
	 message_id TEXT,
	 provider_id TEXT NOT NULL DEFAULT '',
	 model TEXT NOT NULL DEFAULT '',
	 prompt_tokens INTEGER,
	 completion_tokens INTEGER,
	 total_tokens INTEGER,
	 latency_ms INTEGER,
	 streaming INTEGER NOT NULL DEFAULT 0,
	 success INTEGER NOT NULL DEFAULT 0,
	 error_code TEXT NOT NULL DEFAULT '',
	 user_id TEXT NOT NULL,
	 created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS ai_usage_user_created ON ai_usage_records(user_id, created_at);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS provider_capabilities (
	provider TEXT NOT NULL,
	model TEXT NOT NULL,
	supports_chat INTEGER NOT NULL DEFAULT 0,
	supports_tools INTEGER NOT NULL DEFAULT 0,
	supports_stream INTEGER NOT NULL DEFAULT 0,
	supports_json_mode INTEGER NOT NULL DEFAULT 0,
	supports_vision INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (provider, model)
);
CREATE INDEX IF NOT EXISTS provider_capabilities_updated ON provider_capabilities(updated_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS provider_capability_overrides (
	provider_id TEXT NOT NULL,
	model TEXT NOT NULL,
	supports_tools_override INTEGER NOT NULL,
	reason TEXT NOT NULL,
	created_by TEXT NOT NULL,
	expires_at TEXT NOT NULL,
	created_at TEXT NOT NULL,
	PRIMARY KEY (provider_id, model)
);
CREATE INDEX IF NOT EXISTS provider_capability_overrides_expires ON provider_capability_overrides(expires_at);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS tasks (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
	 source TEXT NOT NULL CHECK (source IN ('transfer','software','operations','batch','docker','automation','database','backup')),
 source_id TEXT NOT NULL DEFAULT '',
 host_id TEXT NOT NULL DEFAULT '',
 name TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('queued','running','paused','cancelling','success','failed','cancelled','interrupted')),
 progress INTEGER NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 100),
 attempt INTEGER NOT NULL DEFAULT 1,
 retry_of TEXT NOT NULL DEFAULT '',
 cancel_requested INTEGER NOT NULL DEFAULT 0,
 message TEXT NOT NULL DEFAULT '',
 error_message TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 started_at TEXT,
 finished_at TEXT,
 FOREIGN KEY (user_id) REFERENCES users(id)
);
CREATE INDEX IF NOT EXISTS tasks_user_updated ON tasks(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS tasks_source_updated ON tasks(source, updated_at DESC);
CREATE INDEX IF NOT EXISTS tasks_host_updated ON tasks(host_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS task_logs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 task_id TEXT NOT NULL,
 sequence INTEGER NOT NULL,
 stream TEXT NOT NULL,
 message TEXT NOT NULL,
 created_at TEXT NOT NULL,
 UNIQUE(task_id, sequence),
 FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS task_logs_task_sequence ON task_logs(task_id, sequence);`)
	if err != nil {
		return err
	}
	if err = s.ensureDockerTaskSource(ctx); err != nil {
		return err
	}
	// Backfill the existing durable feature-specific queues so upgrading to
	// V4.1 does not make historical work disappear from Task Center.
	_, err = s.database.ExecContext(ctx, `INSERT OR IGNORE INTO tasks (id,user_id,source,source_id,host_id,name,status,progress,attempt,message,created_at,updated_at)
SELECT id,user_id,'transfer',id,COALESCE(source_host_id,''),'文件传输 ' || source_path,
 CASE status WHEN 'pending' THEN 'queued' WHEN 'interrupted' THEN 'failed' ELSE status END,
 CASE WHEN size > 0 THEN CAST((transferred * 100) / size AS INTEGER) ELSE 0 END,1,'',created_at,updated_at FROM transfer_tasks;
INSERT OR IGNORE INTO tasks (id,user_id,source,source_id,host_id,name,status,progress,attempt,message,error_message,created_at,updated_at,started_at,finished_at)
SELECT id,user_id,'software',id,host_id,operation || ' ' || software,
 CASE status WHEN 'pending' THEN 'queued' ELSE status END,progress,MAX(attempt,1),message,error_message,created_at,created_at,started_at,finished_at FROM software_tasks;`)
	if err != nil {
		return err
	}
	if err = s.ensureTaskRetryIndex(ctx); err != nil {
		return err
	}
	if err = s.applyUserManagementSchema(ctx); err != nil {
		return err
	}
	if err = s.ensureApplicationCenterSchema(ctx); err != nil {
		return err
	}
	if err = s.ensureV88BackupSchema(ctx); err != nil {
		return err
	}
	if err = s.ensureV88ArtifactLockColumns(ctx); err != nil {
		return err
	}
	if err = s.ensureV88RestoreSafetyColumn(ctx); err != nil {
		return err
	}
	if err = s.ensureV88RestoreTargetDatabaseColumn(ctx); err != nil {
		return err
	}
	if err = s.ensureV88RestoreReliabilityColumn(ctx); err != nil {
		return err
	}
	if err = s.ensureHostPlatformSnapshotSchema(ctx); err != nil {
		return err
	}
	if err = s.ensureV11Phase1Schema(ctx); err != nil {
		return err
	}
	if err = s.ensureV11Phase2Schema(ctx); err != nil {
		return err
	}
	if _, err = s.database.ExecContext(ctx, `ALTER TABLE ai_messages ADD COLUMN images_json TEXT NOT NULL DEFAULT '[]'`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	err = nil // an already-present compatible images column is not a migration failure
	// Why a transfer stopped (B4-04, 2026-11 inspection).
	if _, alterErr := s.database.ExecContext(ctx, `ALTER TABLE transfer_tasks ADD COLUMN last_error TEXT NOT NULL DEFAULT ''`); alterErr != nil {
		lower := strings.ToLower(alterErr.Error())
		if !strings.Contains(lower, "duplicate column") && !strings.Contains(lower, "already exists") {
			return alterErr
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if existingVersion.Valid {
		if existingVersion.Int64 < CurrentSchemaVersion {
			_, err = s.database.ExecContext(ctx, `UPDATE schema_version SET version=?, applied_at=?`, CurrentSchemaVersion, now)
		}
	} else {
		_, err = s.database.ExecContext(ctx, `INSERT INTO schema_version(version, applied_at) VALUES (?, ?)`, CurrentSchemaVersion, now)
	}
	return err
}

func (s *Service) ensureCredentialOwnerSchema(ctx context.Context) error {
	rows, err := s.database.QueryContext(ctx, `PRAGMA table_info(credentials)`)
	if err != nil {
		return err
	}
	ownerPresent := false
	for rows.Next() {
		var cid int
		var name, dataType string
		var notNull, primaryKey int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return err
		}
		ownerPresent = ownerPresent || strings.EqualFold(name, "owner_id")
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if !ownerPresent {
		if _, err := s.database.ExecContext(ctx, `ALTER TABLE credentials ADD COLUMN owner_id TEXT REFERENCES users(id) ON DELETE RESTRICT`); err != nil {
			return err
		}
	}
	_, err = s.database.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS credentials_owner_id ON credentials(owner_id)`)
	return err
}

// ensureV11Phase2Schema adds the durable V1.1 product seams that were
// previously represented only by in-process catalog/memory values. The
// records are deliberately append/update friendly so a future PostgreSQL
// runtime can migrate them without changing the API contract. SQLite keeps
// these tables for fixtures and upgrade compatibility only.
func (s *Service) ensureV11Phase2Schema(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_memory_entries (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 scope TEXT NOT NULL CHECK (scope IN ('conversation','user','host','project','task','decision')),
 scope_id TEXT NOT NULL DEFAULT '',
 memory_type TEXT NOT NULL DEFAULT 'fact',
 host_id TEXT NOT NULL DEFAULT '',
 project_id TEXT NOT NULL DEFAULT '',
 task_id TEXT NOT NULL DEFAULT '',
 memory_key TEXT NOT NULL,
 value TEXT NOT NULL,
 source_type TEXT NOT NULL DEFAULT 'user_explicit',
 source_id TEXT NOT NULL DEFAULT '',
 importance REAL NOT NULL DEFAULT .5,
 confidence REAL NOT NULL DEFAULT 1 CHECK (confidence >= 0 AND confidence <= 1),
 evidence_class TEXT NOT NULL DEFAULT 'observed',
 expires_at TEXT,
 last_used_at TEXT,
 deleted_at TEXT,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ai_memory_user_scope_updated ON ai_memory_entries(user_id, scope, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_host_updated ON ai_memory_entries(user_id, host_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_scope_target_updated ON ai_memory_entries(user_id, scope, host_id, project_id, task_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_expiry ON ai_memory_entries(user_id, expires_at, deleted_at);
DROP INDEX IF EXISTS ai_memory_scope_key;
CREATE UNIQUE INDEX IF NOT EXISTS ai_memory_scope_key ON ai_memory_entries(user_id, scope, scope_id, host_id, project_id, task_id, memory_key);
CREATE TABLE IF NOT EXISTS ai_conversation_summaries (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 conversation_id TEXT NOT NULL,
 summary TEXT NOT NULL,
 version INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 UNIQUE(user_id, conversation_id),
 FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
 FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ai_summary_user_updated ON ai_conversation_summaries(user_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS ai_tool_runs (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 host_id TEXT NOT NULL DEFAULT '',
 conversation_id TEXT NOT NULL DEFAULT '',
 tool_name TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('planned','running','success','failed','cancelled')),
 request_id TEXT NOT NULL DEFAULT '',
 started_at TEXT NOT NULL,
 finished_at TEXT,
 error_code TEXT NOT NULL DEFAULT '',
 FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ai_tool_runs_user_started ON ai_tool_runs(user_id, started_at DESC);
CREATE TABLE IF NOT EXISTS ai_execution_plans (
 plan_id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 state TEXT NOT NULL,
 version INTEGER NOT NULL,
 digest TEXT NOT NULL,
 expires_at TEXT NOT NULL,
 payload TEXT NOT NULL,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS ai_execution_plans_user_updated ON ai_execution_plans(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_execution_plans_expiry ON ai_execution_plans(expires_at);
CREATE TABLE IF NOT EXISTS software_catalog_items (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 category TEXT NOT NULL DEFAULT '',
 description TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL CHECK (status IN ('INSTALLABLE','CATALOG_ONLY','BLOCKED','UNSUPPORTED')),
 manifest_json TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS software_catalog_versions (
 catalog_id TEXT NOT NULL,
 version TEXT NOT NULL,
 channel TEXT NOT NULL DEFAULT 'stable',
 status TEXT NOT NULL CHECK (status IN ('INSTALLABLE','CATALOG_ONLY','BLOCKED','UNSUPPORTED')),
 manifest_json TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY (catalog_id, version),
 FOREIGN KEY (catalog_id) REFERENCES software_catalog_items(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS software_dependencies (
 catalog_id TEXT NOT NULL,
 version TEXT NOT NULL DEFAULT '',
 dependency_id TEXT NOT NULL,
 constraint_text TEXT NOT NULL DEFAULT '',
 optional INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY (catalog_id, version, dependency_id),
 FOREIGN KEY (catalog_id) REFERENCES software_catalog_items(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS software_artifacts (
 id TEXT PRIMARY KEY,
 catalog_id TEXT NOT NULL,
 version TEXT NOT NULL,
 os TEXT NOT NULL,
 architecture TEXT NOT NULL,
 url TEXT NOT NULL,
 sha256 TEXT NOT NULL,
 size_bytes INTEGER NOT NULL DEFAULT 0,
 mirror_id TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 FOREIGN KEY (catalog_id) REFERENCES software_catalog_items(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS software_artifacts_lookup ON software_artifacts(catalog_id, version, os, architecture);
CREATE TABLE IF NOT EXISTS software_mirrors (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 url TEXT NOT NULL,
 region TEXT NOT NULL DEFAULT '',
 priority INTEGER NOT NULL DEFAULT 100,
 enabled INTEGER NOT NULL DEFAULT 1,
 health TEXT NOT NULL DEFAULT 'unknown',
 updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS software_blueprints (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 kind TEXT NOT NULL,
 version TEXT NOT NULL,
 manifest_json TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('INSTALLABLE','CATALOG_ONLY','BLOCKED','UNSUPPORTED')),
 updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS task_stages (
 task_id TEXT NOT NULL,
 sequence INTEGER NOT NULL,
 name TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('queued','running','success','failed','cancelled','skipped')),
 progress INTEGER NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 100),
 message TEXT NOT NULL DEFAULT '',
 started_at TEXT,
 finished_at TEXT,
 PRIMARY KEY (task_id, sequence),
 FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS task_stages_task_sequence ON task_stages(task_id, sequence);`)
	if err != nil {
		return err
	}
	for _, column := range []string{"scope_id TEXT NOT NULL DEFAULT ''", "memory_type TEXT NOT NULL DEFAULT 'fact'", "source_type TEXT NOT NULL DEFAULT 'user_explicit'", "source_id TEXT NOT NULL DEFAULT ''", "importance REAL NOT NULL DEFAULT .5", "evidence_class TEXT NOT NULL DEFAULT 'observed'", "last_used_at TEXT", "deleted_at TEXT"} {
		if _, alterErr := s.database.ExecContext(ctx, "ALTER TABLE ai_memory_entries ADD COLUMN "+column); alterErr != nil {
			lower := strings.ToLower(alterErr.Error())
			if !strings.Contains(lower, "duplicate column") && !strings.Contains(lower, "already exists") {
				return alterErr
			}
		}
	}
	return nil
}

// ensureTaskRetryIndex prevents two concurrent callers from creating a second
// child for the same retryable task. Legacy databases may already contain
// duplicate retry rows; keep those rows intact and leave the index absent so
// migration remains non-destructive, while new installations get the durable
// uniqueness guarantee.
func (s *Service) ensureTaskRetryIndex(ctx context.Context) error {
	var duplicates int
	if err := s.database.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT retry_of FROM tasks WHERE retry_of <> '' GROUP BY retry_of HAVING COUNT(*) > 1)`).Scan(&duplicates); err != nil {
		return err
	}
	if duplicates > 0 {
		return nil
	}
	_, err := s.database.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS tasks_retry_parent ON tasks(retry_of) WHERE retry_of <> ''`)
	return err
}

// ensureV11Phase1Schema adds only additive, idempotent V1.1 state. Existing
// databases remain readable and all rows are protected by the owning user
// foreign key so deleting a user cannot leave acknowledgement data behind.
func (s *Service) ensureV11Phase1Schema(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS notification_read_state (
 user_id TEXT NOT NULL,
 notification_id TEXT NOT NULL,
 read_at TEXT NOT NULL,
 PRIMARY KEY (user_id, notification_id),
 FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS notification_read_state_user_read ON notification_read_state(user_id, read_at DESC);`)
	return err
}

func (s *Service) ensureHostPlatformSnapshotSchema(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS host_platform_snapshots (
host_id TEXT PRIMARY KEY,
distribution TEXT NOT NULL DEFAULT '',
distribution_version TEXT NOT NULL DEFAULT '',
architecture TEXT NOT NULL DEFAULT '',
package_manager TEXT NOT NULL DEFAULT '',
kernel TEXT NOT NULL DEFAULT '',
init_system TEXT NOT NULL DEFAULT '',
container_runtime TEXT NOT NULL DEFAULT '',
checked_at TEXT NOT NULL,
source TEXT NOT NULL DEFAULT '',
FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE
);`)
	return err
}

// ensureSoftwareTaskOperation upgrades the original software task table whose
// operation CHECK only allowed install/uninstall. The service also supports
// upgrade, so keeping the old constraint would reject a valid request after
// the task had already been accepted in memory. SQLite cannot alter a CHECK
// constraint; rebuild the three related tables in one transaction and copy
// every durable task, event and log row explicitly.
func (s *Service) ensureSoftwareTaskOperation(ctx context.Context) error {
	var schema sql.NullString
	if err := s.database.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='software_tasks'").Scan(&schema); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if strings.Contains(strings.ToLower(schema.String), "'upgrade'") && strings.Contains(strings.ToLower(schema.String), "'repair'") {
		return nil
	}
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statements := []string{
		`DROP INDEX IF EXISTS software_tasks_user_created`,
		`DROP INDEX IF EXISTS software_tasks_host_status`,
		`DROP INDEX IF EXISTS software_task_events_task_created`,
		`DROP INDEX IF EXISTS software_task_logs_task_sequence`,
		`ALTER TABLE software_task_events RENAME TO software_task_events_legacy`,
		`ALTER TABLE software_task_logs RENAME TO software_task_logs_legacy`,
		`ALTER TABLE software_tasks RENAME TO software_tasks_legacy`,
		`CREATE TABLE software_tasks (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 host_id TEXT NOT NULL,
 host_name TEXT NOT NULL,
 host_address TEXT NOT NULL,
 operation TEXT NOT NULL CHECK (operation IN ('install', 'upgrade', 'repair', 'uninstall')),
 software TEXT NOT NULL,
 version TEXT NOT NULL,
 target_dir TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'success', 'failed', 'cancelled')),
 phase TEXT NOT NULL,
 progress INTEGER NOT NULL DEFAULT 0,
 attempt INTEGER NOT NULL DEFAULT 0,
 cancel_requested INTEGER NOT NULL DEFAULT 0,
 exit_code INTEGER,
 error_code TEXT NOT NULL DEFAULT '',
 error_message TEXT NOT NULL DEFAULT '',
 message TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 started_at TEXT,
 finished_at TEXT,
 worker_heartbeat_at TEXT
);`,
		`CREATE INDEX software_tasks_user_created ON software_tasks(user_id, created_at DESC)`,
		`CREATE INDEX software_tasks_host_status ON software_tasks(host_id, status)`,
		`CREATE TABLE software_task_events (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 task_id TEXT NOT NULL,
 event_type TEXT NOT NULL,
 message TEXT NOT NULL,
 created_at TEXT NOT NULL,
 FOREIGN KEY (task_id) REFERENCES software_tasks(id) ON DELETE CASCADE
);`,
		`CREATE INDEX software_task_events_task_created ON software_task_events(task_id, created_at, id)`,
		`CREATE TABLE software_task_logs (
 task_id TEXT NOT NULL,
 sequence INTEGER NOT NULL,
 stream TEXT NOT NULL,
 message TEXT NOT NULL,
 created_at TEXT NOT NULL,
 PRIMARY KEY (task_id, sequence),
 FOREIGN KEY (task_id) REFERENCES software_tasks(id) ON DELETE CASCADE
);`,
		`CREATE INDEX software_task_logs_task_sequence ON software_task_logs(task_id, sequence)`,
		`INSERT INTO software_tasks (id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,exit_code,error_code,error_message,message,created_at,started_at,finished_at,worker_heartbeat_at)
 SELECT id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,exit_code,error_code,error_message,message,created_at,started_at,finished_at,worker_heartbeat_at FROM software_tasks_legacy`,
		`INSERT INTO software_task_events (id,task_id,event_type,message,created_at) SELECT id,task_id,event_type,message,created_at FROM software_task_events_legacy`,
		`INSERT INTO software_task_logs (task_id,sequence,stream,message,created_at) SELECT task_id,sequence,stream,message,created_at FROM software_task_logs_legacy`,
		`DROP TABLE software_task_events_legacy`,
		`DROP TABLE software_task_logs_legacy`,
		`DROP TABLE software_tasks_legacy`,
	}
	for _, statement := range statements {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("software task schema migration failed at %q: %w", statement, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("software task schema migration commit failed: %w", err)
	}
	return nil
}

func (s *Service) ensureV88BackupSchema(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS v88_backup_storage (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 kind TEXT NOT NULL,
 root TEXT NOT NULL,
 enabled INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS v88_backup_artifacts (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 source_json TEXT NOT NULL,
 host_id TEXT NOT NULL DEFAULT '',
 policy_id TEXT NOT NULL DEFAULT '',
 storage_id TEXT NOT NULL,
 path TEXT NOT NULL,
 format TEXT NOT NULL,
 size INTEGER NOT NULL,
 checksum TEXT NOT NULL,
 created_at TEXT NOT NULL,
 expires_at TEXT,
 state TEXT NOT NULL,
 verification TEXT NOT NULL,
 manifest_version TEXT NOT NULL,
 metadata_json TEXT NOT NULL DEFAULT '{}',
 locked INTEGER NOT NULL DEFAULT 0,
 lock_owner TEXT NOT NULL DEFAULT '',
 lock_acquired_at TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS v88_backup_artifacts_created ON v88_backup_artifacts(created_at DESC);
CREATE TABLE IF NOT EXISTS v88_backup_policies (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 source_json TEXT NOT NULL,
 storage_id TEXT NOT NULL,
 schedule TEXT NOT NULL,
 cron TEXT NOT NULL DEFAULT '',
 retention_count INTEGER NOT NULL,
 max_age_days INTEGER NOT NULL DEFAULT 0,
 enabled INTEGER NOT NULL DEFAULT 1,
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS v88_backup_policies_enabled ON v88_backup_policies(enabled, updated_at DESC);
CREATE TABLE IF NOT EXISTS v88_backup_jobs (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 task_id TEXT NOT NULL,
 artifact_id TEXT NOT NULL,
 source_json TEXT NOT NULL,
 storage_id TEXT NOT NULL,
 policy_id TEXT NOT NULL DEFAULT '',
 plan_id TEXT NOT NULL,
 state TEXT NOT NULL,
 progress INTEGER NOT NULL DEFAULT 0,
 cancellable INTEGER NOT NULL DEFAULT 0,
 attempt INTEGER NOT NULL DEFAULT 1,
 retry_of TEXT NOT NULL DEFAULT '',
 idempotency_key TEXT NOT NULL DEFAULT '',
 payload_json TEXT NOT NULL DEFAULT '{}',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS v88_backup_jobs_updated ON v88_backup_jobs(updated_at DESC);
CREATE TABLE IF NOT EXISTS v88_restore_jobs (
 id TEXT PRIMARY KEY,
 artifact_id TEXT NOT NULL,
 safety_artifact_id TEXT NOT NULL DEFAULT '',
 task_id TEXT NOT NULL DEFAULT '',
 plan_id TEXT NOT NULL,
 target_path TEXT NOT NULL,
 target_database TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL,
 progress INTEGER NOT NULL DEFAULT 0,
 cancellable INTEGER NOT NULL DEFAULT 0,
 error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 reliability_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS v88_restore_jobs_updated ON v88_restore_jobs(updated_at DESC);`)
	return err
}

// ensureV88RestoreSafetyColumn upgrades databases created by the first V8.8
// cut where the restore table did not yet persist the safety artifact link.
// This is forward-only and safe to run on every startup.
func (s *Service) ensureV88RestoreSafetyColumn(ctx context.Context) error {
	rows, err := s.database.QueryContext(ctx, `PRAGMA table_info(v88_restore_jobs)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		if name == "safety_artifact_id" {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		_, err = s.database.ExecContext(ctx, `ALTER TABLE v88_restore_jobs ADD COLUMN safety_artifact_id TEXT NOT NULL DEFAULT ''`)
	}
	return err
}

func (s *Service) ensureV88ArtifactLockColumns(ctx context.Context) error {
	if err := s.ensureV88ArtifactColumn(ctx, "lock_owner", `ALTER TABLE v88_backup_artifacts ADD COLUMN lock_owner TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	return s.ensureV88ArtifactColumn(ctx, "lock_acquired_at", `ALTER TABLE v88_backup_artifacts ADD COLUMN lock_acquired_at TEXT NOT NULL DEFAULT ''`)
}

func (s *Service) ensureV88ArtifactColumn(ctx context.Context, wanted, alter string) error {
	rows, err := s.database.QueryContext(ctx, `PRAGMA table_info(v88_backup_artifacts)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		if name == wanted {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		_, err = s.database.ExecContext(ctx, alter)
	}
	return err
}

func (s *Service) ensureV88RestoreTargetDatabaseColumn(ctx context.Context) error {
	return s.ensureV88RestoreColumn(ctx, "target_database", `ALTER TABLE v88_restore_jobs ADD COLUMN target_database TEXT NOT NULL DEFAULT ''`)
}

func (s *Service) ensureV88RestoreReliabilityColumn(ctx context.Context) error {
	return s.ensureV88RestoreColumn(ctx, "reliability_json", `ALTER TABLE v88_restore_jobs ADD COLUMN reliability_json TEXT NOT NULL DEFAULT '{}'`)
}

func (s *Service) ensureV88RestoreColumn(ctx context.Context, wanted, alter string) error {
	rows, err := s.database.QueryContext(ctx, `PRAGMA table_info(v88_restore_jobs)`)
	if err != nil {
		return err
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return err
		}
		if name == wanted {
			found = true
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if !found {
		_, err = s.database.ExecContext(ctx, alter)
	}
	return err
}

func (s *Service) ensureApplicationCenterSchema(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS app_templates (
 id TEXT PRIMARY KEY,
 slug TEXT NOT NULL UNIQUE,
 name TEXT NOT NULL,
 description TEXT NOT NULL DEFAULT '',
 category TEXT NOT NULL DEFAULT '',
 publisher TEXT NOT NULL DEFAULT '',
 official INTEGER NOT NULL DEFAULT 0,
 runtime_type TEXT NOT NULL,
 metadata_json TEXT NOT NULL DEFAULT '{}',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS app_templates_category ON app_templates(category, name);
CREATE TABLE IF NOT EXISTS app_template_versions (
 template_id TEXT NOT NULL,
 version TEXT NOT NULL,
 release_notes TEXT NOT NULL DEFAULT '',
 deployment_id TEXT NOT NULL,
 created_at TEXT NOT NULL,
 PRIMARY KEY (template_id, version),
 FOREIGN KEY (template_id) REFERENCES app_templates(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS app_instances (
 id TEXT PRIMARY KEY,
 template_id TEXT NOT NULL,
 template_version TEXT NOT NULL,
 name TEXT NOT NULL,
 host_id TEXT NOT NULL,
 deployment_task_id TEXT,
 status TEXT NOT NULL,
 runtime_type TEXT NOT NULL,
 compose_project TEXT NOT NULL DEFAULT '',
 compose_file TEXT NOT NULL DEFAULT '',
 ports_json TEXT NOT NULL DEFAULT '[]',
 volumes_json TEXT NOT NULL DEFAULT '[]',
 health_status TEXT NOT NULL DEFAULT 'unknown',
 health_reason TEXT NOT NULL DEFAULT '',
 health_checked_at TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS app_instances_host_status ON app_instances(host_id, status, updated_at DESC);
CREATE INDEX IF NOT EXISTS app_instances_template ON app_instances(template_id, updated_at DESC);
CREATE TABLE IF NOT EXISTS app_instance_configs (
 instance_id TEXT NOT NULL,
 key TEXT NOT NULL,
 value_json TEXT NOT NULL DEFAULT '',
 is_secret INTEGER NOT NULL DEFAULT 0,
 updated_at TEXT NOT NULL,
 PRIMARY KEY (instance_id, key),
 FOREIGN KEY (instance_id) REFERENCES app_instances(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS app_instance_secrets (
 instance_id TEXT NOT NULL,
 key TEXT NOT NULL,
 ciphertext TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 PRIMARY KEY (instance_id, key),
 FOREIGN KEY (instance_id) REFERENCES app_instances(id) ON DELETE CASCADE
);
CREATE TABLE IF NOT EXISTS app_deployments (
 id TEXT PRIMARY KEY,
 instance_id TEXT NOT NULL,
 task_id TEXT NOT NULL DEFAULT '',
 operation TEXT NOT NULL,
 from_version TEXT NOT NULL DEFAULT '',
 to_version TEXT NOT NULL DEFAULT '',
 status TEXT NOT NULL,
 error TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 FOREIGN KEY (instance_id) REFERENCES app_instances(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS app_deployments_instance_created ON app_deployments(instance_id, created_at DESC);`)
	if err != nil {
		return err
	}
	_, err = s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS app_operation_leases (
 instance_id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 operation TEXT NOT NULL,
 version INTEGER NOT NULL,
 lease_until TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 FOREIGN KEY (instance_id) REFERENCES app_instances(id) ON DELETE CASCADE
); CREATE INDEX IF NOT EXISTS app_operation_leases_expiry ON app_operation_leases(lease_until);`)
	return err
}

func (s *Service) ensureDockerAccessMode(ctx context.Context) error {
	_, err := s.database.ExecContext(ctx, "ALTER TABLE docker_hosts ADD COLUMN access_mode TEXT NOT NULL DEFAULT ''")
	if err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	return nil
}

func (s *Service) ensureAuditMetadata(ctx context.Context) error {
	for _, column := range []string{
		"ALTER TABLE audit_events ADD COLUMN provider_id TEXT",
		"ALTER TABLE audit_events ADD COLUMN model TEXT",
		"ALTER TABLE audit_events ADD COLUMN started_at TEXT",
		"ALTER TABLE audit_events ADD COLUMN completed_at TEXT",
	} {
		if _, err := s.database.ExecContext(ctx, column); err != nil &&
			!strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}
	return nil
}

// ensureAuditChain adds the audit hash chain (see internal/audit/chain.go).
func (s *Service) ensureAuditChain(ctx context.Context) error {
	for _, statement := range []string{
		"ALTER TABLE audit_events ADD COLUMN chain_seq INTEGER",
		"ALTER TABLE audit_events ADD COLUMN prev_hash TEXT",
		"ALTER TABLE audit_events ADD COLUMN row_hash TEXT",
	} {
		if _, err := s.database.ExecContext(ctx, statement); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}
	_, err := s.database.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS audit_events_chain_seq ON audit_events(chain_seq) WHERE chain_seq IS NOT NULL;
CREATE TABLE IF NOT EXISTS audit_chain (id INTEGER PRIMARY KEY CHECK (id = 1), seq INTEGER NOT NULL, hash TEXT NOT NULL, pruned_seq INTEGER NOT NULL DEFAULT 0, pruned_hash TEXT NOT NULL DEFAULT '');
INSERT INTO audit_chain (id, seq, hash, pruned_seq, pruned_hash) VALUES (1, 0, '', 0, '') ON CONFLICT (id) DO NOTHING;`)
	return err
}

func (s *Service) ensureLicenseEdition(ctx context.Context) error {
	for _, column := range []string{
		"ALTER TABLE licenses ADD COLUMN edition TEXT NOT NULL DEFAULT 'community'",
		"ALTER TABLE licenses ADD COLUMN features TEXT NOT NULL DEFAULT '[]'",
	} {
		if _, err := s.database.ExecContext(ctx, column); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
			return err
		}
	}
	return nil
}

// ensureDockerTaskSource upgrades the V4.1 task CHECK constraint without
// dropping task or task-log data. SQLite cannot alter a CHECK constraint, so
// the two related tables are copied through temporary names when an older
// schema is detected.
func (s *Service) ensureDockerTaskSource(ctx context.Context) error {
	var schema sql.NullString
	if err := s.database.QueryRowContext(ctx, "SELECT sql FROM sqlite_master WHERE type='table' AND name='tasks'").Scan(&schema); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	lowerSchema := strings.ToLower(schema.String)
	if strings.Contains(lowerSchema, "'docker'") && strings.Contains(lowerSchema, "'automation'") && strings.Contains(lowerSchema, "'database'") && strings.Contains(lowerSchema, "'backup'") && strings.Contains(lowerSchema, "'cancelling'") && strings.Contains(lowerSchema, "'interrupted'") {
		return nil
	}
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statements := []string{`DROP INDEX IF EXISTS tasks_user_updated`, `DROP INDEX IF EXISTS tasks_source_updated`, `DROP INDEX IF EXISTS tasks_host_updated`, `DROP INDEX IF EXISTS task_logs_task_sequence`, `ALTER TABLE task_logs RENAME TO task_logs_legacy`, `ALTER TABLE tasks RENAME TO tasks_legacy`, `CREATE TABLE tasks (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL,
 source TEXT NOT NULL CHECK (source IN ('transfer','software','operations','batch','docker','automation','database','backup')),
 source_id TEXT NOT NULL DEFAULT '',
 host_id TEXT NOT NULL DEFAULT '',
 name TEXT NOT NULL,
 status TEXT NOT NULL CHECK (status IN ('queued','running','paused','cancelling','success','failed','cancelled','interrupted')),
 progress INTEGER NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 100),
 attempt INTEGER NOT NULL DEFAULT 1,
 retry_of TEXT NOT NULL DEFAULT '',
 cancel_requested INTEGER NOT NULL DEFAULT 0,
 message TEXT NOT NULL DEFAULT '',
 error_message TEXT NOT NULL DEFAULT '',
 created_at TEXT NOT NULL,
 updated_at TEXT NOT NULL,
 started_at TEXT,
 finished_at TEXT,
 FOREIGN KEY (user_id) REFERENCES users(id)
);`, `CREATE INDEX tasks_user_updated ON tasks(user_id, updated_at DESC)`, `CREATE INDEX tasks_source_updated ON tasks(source, updated_at DESC)`, `CREATE INDEX tasks_host_updated ON tasks(host_id, updated_at DESC)`, `CREATE TABLE task_logs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 task_id TEXT NOT NULL,
 sequence INTEGER NOT NULL,
 stream TEXT NOT NULL,
 message TEXT NOT NULL,
 created_at TEXT NOT NULL,
 UNIQUE(task_id, sequence),
 FOREIGN KEY (task_id) REFERENCES tasks(id) ON DELETE CASCADE
	);`, `CREATE INDEX task_logs_task_sequence ON task_logs(task_id, sequence)`, `INSERT INTO tasks SELECT * FROM tasks_legacy`, `INSERT INTO task_logs SELECT * FROM task_logs_legacy`, `DROP TABLE task_logs_legacy`, `DROP TABLE tasks_legacy`}
	for _, statement := range statements {
		if _, err = tx.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// applyUserManagementSchema idempotently adds the v4.2 user-management columns
// and the user_host_permissions table, copying any legacy user_host_access rows.
func (s *Service) applyUserManagementSchema(ctx context.Context) error {
	for _, column := range []string{
		"ALTER TABLE users ADD COLUMN status TEXT NOT NULL DEFAULT 'active'",
		"ALTER TABLE users ADD COLUMN last_login_at TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE users ADD COLUMN deleted_at TEXT NOT NULL DEFAULT ''",
		"ALTER TABLE users ADD COLUMN password_reset_required INTEGER NOT NULL DEFAULT 0",
		"ALTER TABLE users ADD COLUMN password_reset_expires_at TEXT NOT NULL DEFAULT ''",
	} {
		if _, err := s.database.ExecContext(ctx, column); err != nil {
			// Column already present on an upgraded database.
			if !strings.Contains(err.Error(), "duplicate column") {
				return err
			}
		}
	}
	if _, err := s.database.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS user_host_permissions (
id INTEGER PRIMARY KEY AUTOINCREMENT,
user_id TEXT NOT NULL,
host_id TEXT NOT NULL,
created_at TEXT NOT NULL,
UNIQUE (user_id, host_id),
FOREIGN KEY (user_id) REFERENCES users(id),
FOREIGN KEY (host_id) REFERENCES hosts(id));`); err != nil {
		return err
	}
	// Grant levels (view/operate/manage), expiry and host-group grants.
	for _, statement := range []string{
		"ALTER TABLE user_host_permissions ADD COLUMN level TEXT NOT NULL DEFAULT 'operate'",
		"ALTER TABLE user_host_permissions ADD COLUMN expires_at TEXT",
		"CREATE TABLE IF NOT EXISTS user_host_group_permissions (user_id TEXT NOT NULL, group_id TEXT NOT NULL, created_at TEXT NOT NULL, level TEXT NOT NULL DEFAULT 'operate', expires_at TEXT, PRIMARY KEY (user_id, group_id))",
	} {
		if _, err := s.database.ExecContext(ctx, statement); err != nil && !strings.Contains(err.Error(), "duplicate column") {
			return err
		}
	}
	// Carry forward legacy grants so existing member access keeps working.
	_, err := s.database.ExecContext(ctx, `INSERT OR IGNORE INTO user_host_permissions (user_id, host_id, created_at)
SELECT user_id, host_id, created_at FROM user_host_access`)
	return err
}
func (s *Service) MigrateV3(ctx context.Context, sourcePath string) (Result, error) {
	if sourcePath == "" {
		return Result{}, errors.New("v3 database path is required")
	}
	if _, err := os.Stat(sourcePath); err != nil {
		return Result{}, fmt.Errorf("v3 database: %w", err)
	}
	var migrated string
	err := s.database.QueryRowContext(ctx, "SELECT name FROM v4_data_migrations WHERE name = ?", migrationName).Scan(&migrated)
	if err == nil {
		return Result{}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Result{}, err
	}
	snapshotPath, err := s.snapshotV3(ctx, sourcePath)
	if err != nil {
		return Result{}, err
	}
	source, err := openReadOnly(snapshotPath)
	if err != nil {
		return Result{}, err
	}
	defer source.Close()
	tx, err := s.database.BeginTx(ctx, nil)
	if err != nil {
		return Result{}, err
	}
	result := Result{Migrated: true, BackupPath: snapshotPath}
	if err := copyUsers(ctx, tx, source, &result); err != nil {
		tx.Rollback()
		return Result{}, err
	}
	if err := copyCredentials(ctx, tx, source, &result); err != nil {
		tx.Rollback()
		return Result{}, err
	}
	if err := copyHosts(ctx, tx, source, &result); err != nil {
		tx.Rollback()
		return Result{}, err
	}
	if err := copyAccess(ctx, tx, source, &result); err != nil {
		tx.Rollback()
		return Result{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO v4_data_migrations (name, source_path, applied_at) VALUES (?, ?, ?)", migrationName, filepath.Clean(sourcePath), time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		tx.Rollback()
		return Result{}, err
	}
	if err := tx.Commit(); err != nil {
		return Result{}, err
	}
	return result, nil
}
func (s *Service) snapshotV3(ctx context.Context, sourcePath string) (string, error) {
	cleanSource := filepath.Clean(sourcePath)
	info, err := os.Stat(cleanSource)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(s.snapshotRoot, 0700); err != nil {
		return "", err
	}
	identity := fmt.Sprintf("%s:%d:%d", cleanSource, info.Size(), info.ModTime().UTC().UnixNano())
	digest := sha256.Sum256([]byte(identity))
	destination := filepath.Join(s.snapshotRoot, hex.EncodeToString(digest[:])+".db")
	if _, err = os.Stat(destination); err == nil {
		return destination, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	source, err := openReadOnly(cleanSource)
	if err != nil {
		return "", err
	}
	defer source.Close()
	if _, err = source.ExecContext(ctx, "VACUUM INTO "+sqliteLiteral(destination)); err != nil {
		return "", fmt.Errorf("create V3 migration snapshot: %w", err)
	}
	return destination, nil
}
func openReadOnly(path string) (*sql.DB, error) {
	return sql.Open("sqlite", "file:"+filepath.ToSlash(filepath.Clean(path))+"?mode=ro")
}
func sqliteLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
func copyUsers(ctx context.Context, target *sql.Tx, source *sql.DB, result *Result) error {
	rows, err := source.QueryContext(ctx, "SELECT id, username, role, password_salt, password_hash, enabled, created_at, updated_at FROM users")
	if err != nil {
		return fmt.Errorf("read V3 users: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, username, role, salt, hash, created, updated string
		var enabled int
		if err = rows.Scan(&id, &username, &role, &salt, &hash, &enabled, &created, &updated); err != nil {
			return err
		}
		if _, err = target.ExecContext(ctx, "INSERT INTO users (id,username,role,password_salt,password_hash,enabled,status,last_login_at,deleted_at,created_at,updated_at) VALUES (?,?,?,?,?,?,'active','','',?,?)", id, username, role, salt, hash, enabled, created, updated); err != nil {
			return err
		}
		result.Users++
	}
	return rows.Err()
}
func copyCredentials(ctx context.Context, target *sql.Tx, source *sql.DB, result *Result) error {
	rows, err := source.QueryContext(ctx, "SELECT id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, created_at, updated_at FROM credentials")
	if err != nil {
		return fmt.Errorf("read V3 credentials: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, kind, username, created, updated string
		var password, key sql.NullString
		var version int
		if err = rows.Scan(&id, &name, &kind, &username, &password, &key, &version, &created, &updated); err != nil {
			return err
		}
		if _, err = target.ExecContext(ctx, "INSERT INTO credentials (id,name,type,username,encrypted_password,encrypted_private_key,encryption_version,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?)", id, name, kind, username, password, key, version, created, updated); err != nil {
			return err
		}
		result.Credentials++
	}
	return rows.Err()
}
func copyHosts(ctx context.Context, target *sql.Tx, source *sql.DB, result *Result) error {
	rows, err := source.QueryContext(ctx, "SELECT id, name, address, ssh_port, rdp_port, os, environment, monitor_type, connection_mode, credential_id, enabled, created_at, updated_at, migration_source_id FROM hosts")
	if err != nil {
		return fmt.Errorf("read V3 hosts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, name, address, osName, environment, monitor, mode, created, updated string
		var ssh, rdp, enabled int
		var credential, migrationID sql.NullString
		if err = rows.Scan(&id, &name, &address, &ssh, &rdp, &osName, &environment, &monitor, &mode, &credential, &enabled, &created, &updated, &migrationID); err != nil {
			return err
		}
		if _, err = target.ExecContext(ctx, "INSERT INTO hosts VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", id, name, address, ssh, rdp, osName, environment, monitor, mode, credential, enabled, created, updated, migrationID); err != nil {
			return err
		}
		result.Hosts++
	}
	return rows.Err()
}
func copyAccess(ctx context.Context, target *sql.Tx, source *sql.DB, result *Result) error {
	rows, err := source.QueryContext(ctx, "SELECT user_id, host_id, created_at FROM user_host_access")
	if err != nil {
		return fmt.Errorf("read V3 host access: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var user, host, created string
		if err = rows.Scan(&user, &host, &created); err != nil {
			return err
		}
		if _, err = target.ExecContext(ctx, "INSERT INTO user_host_access VALUES (?, ?, ?)", user, host, created); err != nil {
			return err
		}
		result.Assignments++
	}
	return rows.Err()
}
