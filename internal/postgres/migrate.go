package postgres

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "modernc.org/sqlite"
)

var identifierPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// MigrationReport is safe to persist as JSON. It contains counts and error
// state only; credentials and row contents are never included.
type MigrationReport struct {
	StartedAt       time.Time        `json:"startedAt"`
	FinishedAt      time.Time        `json:"finishedAt"`
	Source          string           `json:"source"`
	SourceMutated   bool             `json:"sourceMutated"`
	Committed       bool             `json:"committed"`
	Tables          []TableMigration `json:"tables"`
	OwnershipChecks int              `json:"ownershipChecks"`
	Error           string           `json:"error,omitempty"`
}

type TableMigration struct {
	Table            string `json:"table"`
	SourceRows       int    `json:"sourceRows"`
	TargetRows       int    `json:"targetRows"`
	TargetRowsBefore int    `json:"targetRowsBefore"`
	TargetRowsAfter  int    `json:"targetRowsAfter"`
	InsertedRows     int    `json:"insertedRows"`
	Conflicts        int    `json:"conflicts"`
	OmittedRows      int    `json:"omittedRows,omitempty"`
	OmissionReason   string `json:"omissionReason,omitempty"`
	Skipped          bool   `json:"skipped"`
	Verified         bool   `json:"verified"`
}

// CoreTableOrder preserves foreign-key dependencies. Tables not present in a
// historical SQLite source are skipped; the target schema remains untouched
// until the complete transaction commits.
var CoreTableOrder = []string{
	"users", "credentials", "hosts", "host_groups", "host_group_bindings", "host_tags", "host_tag_bindings", "host_inventory",
	"docker_hosts", "docker_containers", "docker_images", "user_host_access", "user_host_permissions", "sessions",
	"monitoring_samples", "monitoring_settings", "monitoring_components", "monitoring_targets", "monitoring_artifacts",
	"agents", "agent_enrollments", "agent_assets", "transfer_tasks",
	"tasks", "task_stages", "task_logs", "task_events", "audit_events", "notifications", "notification_read_state",
	"system_logs", "health_checks",
	"ai_conversations", "ai_conversation_summaries", "ai_messages", "ai_usage_records", "ai_memory_entries", "ai_tool_runs", "ai_execution_plans", "ai_providers", "provider_capabilities", "provider_capability_overrides",
	"software_catalog_items", "software_catalog_versions", "software_dependencies", "software_artifacts", "software_mirrors", "software_blueprints", "software_tasks", "software_task_events", "software_task_logs",
	"deployments", "deployment_steps", "deployment_tasks", "deployment_task_logs", "backups", "backup_policies", "database_backups", "settings", "prometheus_configs", "monitoring_configs", "alert_rules", "alert_instances", "alert_events",
	"host_platform_snapshots", "licenses", "plugins", "mcp_connectors", "automation_workflows", "automation_runs",
	"v88_backup_storage", "v88_backup_artifacts", "v88_backup_policies", "v88_backup_jobs", "v88_restore_jobs",
	"app_templates", "app_template_versions", "app_instances", "app_instance_configs", "app_instance_secrets", "app_deployments", "app_operation_leases",
	"vmlab_capacity", "vmlab_images", "vmlab_networks", "vmlab_instances", "vmlab_ip_leases", "vmlab_disks", "vmlab_operations",
}

var migrationColumns = map[string][]string{
	"users":                         {"id", "username", "role", "password_salt", "password_hash", "enabled", "status", "deleted_at", "password_reset_required", "password_reset_expires_at", "last_login_at", "created_at", "updated_at"},
	"credentials":                   {"id", "name", "type", "username", "encrypted_password", "encrypted_private_key", "encryption_version", "owner_id", "created_at", "updated_at"},
	"hosts":                         {"id", "name", "address", "ssh_port", "rdp_port", "os", "environment", "monitor_type", "connection_mode", "credential_id", "enabled", "migration_source_id", "created_at", "updated_at"},
	"host_groups":                   {"id", "name", "description", "created_at", "updated_at"},
	"host_group_bindings":           {"host_id", "group_id", "updated_at"},
	"host_tags":                     {"id", "name", "color", "created_at", "updated_at"},
	"host_tag_bindings":             {"host_id", "tag_id", "updated_at"},
	"host_inventory":                {"id", "host_id", "category", "key", "value", "updated_at"},
	"docker_hosts":                  {"id", "host_id", "docker_version", "compose_version", "access_mode", "installed", "running", "status", "updated_at"},
	"docker_containers":             {"id", "host_id", "container_id", "name", "image", "status", "ports", "created_at"},
	"docker_images":                 {"id", "host_id", "image_id", "repository", "tag", "size", "created_at"},
	"user_host_access":              {"user_id", "host_id", "created_at"},
	"user_host_permissions":         {"id", "user_id", "host_id", "created_at"},
	"user_host_group_permissions":   {"user_id", "group_id", "created_at"},
	"sessions":                      {"token_hash", "user_id", "selected_host_id", "expires_at", "created_at"},
	"monitoring_samples":            {"host_id", "captured_at", "cpu_usage", "memory_usage", "disk_usage", "disk_io_read", "disk_io_write", "network_receive", "network_transmit", "load_one", "process_count"},
	"monitoring_settings":           {"id", "enabled", "retention_days", "prometheus_url", "grafana_enabled", "grafana_url", "collection_mode", "updated_at"},
	"monitoring_components":         {"host_id", "component", "state", "task_id", "reason", "updated_at"},
	"monitoring_targets":            {"host_id", "endpoint", "collection_mode", "managed", "updated_at"},
	"monitoring_artifacts":          {"id", "component", "os", "architecture", "filename", "sha256", "cache_path", "source_region", "created_at"},
	"agents":                        {"agent_id", "host_id", "credential_hash", "registration_hash", "registration_expires_at", "registration_used_at", "version", "last_heartbeat_at", "status", "identity_json", "latest_sample_json", "created_at", "updated_at"},
	"agent_enrollments":             {"token_hash", "expires_at", "used_at", "created_by", "created_at"},
	"agent_assets":                  {"agent_id", "machine_id", "reported_ips_json", "observed_remote_ip", "updated_at"},
	"transfer_tasks":                {"id", "user_id", "source_type", "source_host_id", "source_path", "destination_type", "destination_host_id", "destination_path", "size", "transferred", "checksum", "status", "created_at", "updated_at"},
	"tasks":                         {"id", "user_id", "source", "source_id", "host_id", "name", "status", "progress", "attempt", "retry_of", "cancel_requested", "lease_owner", "lease_expires_at", "message", "error_message", "created_at", "updated_at", "started_at", "finished_at"},
	"task_stages":                   {"task_id", "sequence", "name", "status", "progress", "message", "started_at", "finished_at"},
	"task_logs":                     {"id", "task_id", "sequence", "stream", "message", "created_at"},
	"task_events":                   {"id", "task_id", "event_type", "payload", "created_at"},
	"audit_events":                  {"id", "user_id", "username", "role", "action", "host_id", "target", "outcome", "message", "provider_id", "model", "started_at", "completed_at", "created_at"},
	"notifications":                 {"id", "user_id", "kind", "title", "body", "read_at", "created_at"},
	"notification_read_state":       {"user_id", "notification_id", "read_at"},
	"system_logs":                   {"id", "source", "level", "user_id", "host_id", "task_id", "message", "created_at"},
	"health_checks":                 {"id", "user_id", "host_id", "score", "status", "items_json", "created_at"},
	"ai_conversations":              {"id", "title", "user_id", "default_host_id", "created_at", "updated_at"},
	"ai_knowledge":                  {"id", "problem", "solution", "analysis", "created_at"},
	"ai_messages":                   {"id", "conversation_id", "role", "content", "model", "provider_id", "host_id", "context_type", "created_at"},
	"ai_usage_records":              {"id", "conversation_id", "message_id", "provider_id", "model", "prompt_tokens", "completion_tokens", "total_tokens", "latency_ms", "streaming", "success", "error_code", "user_id", "created_at"},
	"ai_conversation_summaries":     {"id", "user_id", "conversation_id", "summary", "version", "created_at", "updated_at"},
	"ai_memory_entries":             {"id", "user_id", "scope", "scope_id", "memory_type", "host_id", "project_id", "task_id", "memory_key", "value", "source_type", "source_id", "importance", "confidence", "evidence_class", "expires_at", "last_used_at", "deleted_at", "created_at", "updated_at"},
	"ai_tool_runs":                  {"id", "user_id", "host_id", "conversation_id", "tool_name", "status", "request_id", "started_at", "finished_at", "error_code"},
	"ai_execution_plans":            {"plan_id", "user_id", "state", "version", "digest", "expires_at", "payload", "created_at", "updated_at"},
	"ai_providers":                  {"id", "name", "kind", "base_url", "model", "reasoning", "enabled", "api_key_enc", "created_at", "updated_at"},
	"provider_capabilities":         {"provider", "model", "supports_chat", "supports_tools", "supports_stream", "supports_json_mode", "supports_vision", "updated_at"},
	"provider_capability_overrides": {"provider_id", "model", "supports_tools_override", "reason", "created_by", "expires_at", "created_at"},
	"software_catalog_items":        {"id", "name", "category", "description", "status", "manifest_json", "updated_at"},
	"software_catalog_versions":     {"catalog_id", "version", "channel", "status", "manifest_json", "updated_at"},
	"software_dependencies":         {"catalog_id", "version", "dependency_id", "constraint_text", "optional"},
	"software_artifacts":            {"id", "catalog_id", "version", "os", "architecture", "url", "sha256", "size_bytes", "mirror_id", "created_at"},
	"software_mirrors":              {"id", "name", "url", "region", "priority", "enabled", "health", "updated_at"},
	"software_blueprints":           {"id", "name", "kind", "version", "manifest_json", "status", "updated_at"},
	"software_tasks":                {"id", "user_id", "host_id", "host_name", "host_address", "operation", "software", "version", "target_dir", "status", "phase", "progress", "attempt", "cancel_requested", "exit_code", "error_code", "error_message", "message", "created_at", "started_at", "finished_at", "worker_heartbeat_at"},
	"software_task_events":          {"id", "task_id", "event_type", "message", "created_at"},
	"software_task_logs":            {"task_id", "sequence", "stream", "message", "created_at"},
	"deployments":                   {"id", "user_id", "host_id", "name", "status", "metadata", "created_at", "updated_at"},
	"deployment_steps":              {"id", "deployment_id", "sequence", "name", "status", "metadata", "created_at", "updated_at"},
	"deployment_tasks":              {"id", "user_id", "deployment_id", "deployment_name", "application_instance_id", "host_id", "status", "phase", "progress", "error", "rollback_available", "recovery_state", "retry_of", "attempt", "pre_state", "applied_steps", "rollback_steps", "created_at", "updated_at"},
	"deployment_task_logs":          {"id", "task_id", "phase", "message", "level", "created_at"},
	"backups":                       {"id", "kind", "name", "path", "sha256", "size", "created_at"},
	"backup_policies":               {"id", "name", "kind", "frequency", "retention", "storage", "target", "enabled", "created_at", "updated_at"},
	"database_backups":              {"id", "host_id", "engine", "database_name", "path", "sha256", "created_at"},
	"settings":                      {"key", "value", "updated_at"},
	"prometheus_configs":            {"id", "mode", "url", "config_json", "enabled", "updated_at"},
	"monitoring_configs":            {"id", "mode", "url", "config_json", "enabled", "updated_at"},
	"alert_rules":                   {"id", "name", "host_id", "metric", "operator", "threshold", "severity", "duration_seconds", "recovery_duration_seconds", "cooldown_seconds", "channel_id", "enabled", "created_at", "updated_at"},
	"alert_instances":               {"id", "rule_id", "host_id", "mount_point", "state", "host_name_snapshot", "host_address_snapshot", "rule_name_snapshot", "metric", "operator", "threshold", "severity", "first_observed_at", "fired_at", "last_observed_at", "normal_observed_at", "resolved_at", "resolved_reason", "current_value", "peak_value", "created_at", "updated_at"},
	"alert_events":                  {"id", "alert_instance_id", "event_type", "message", "occurred_at", "created_at"},
	"host_platform_snapshots":       {"host_id", "distribution", "distribution_version", "architecture", "package_manager", "kernel", "init_system", "container_runtime", "checked_at", "source"},
	"licenses":                      {"id", "version", "edition", "features", "expires_at", "max_agents", "max_users", "issued_at"},
	"plugins":                       {"id", "name", "version", "author", "description", "type", "frontend", "backend", "dependencies", "capabilities", "permissions", "mcp_tools", "source", "status", "enabled", "built_in", "installed", "contract_json", "updated_at"},
	"mcp_connectors":                {"id", "name", "version", "type", "status", "manifest", "created_at", "updated_at"},
	"automation_workflows":          {"id", "name", "trigger", "schedule", "actions", "enabled", "created_at", "updated_at"},
	"automation_runs":               {"id", "workflow_id", "user_id", "status", "message", "created_at", "finished_at"},
	"v88_backup_storage":            {"id", "name", "kind", "root", "enabled", "created_at"},
	"v88_backup_artifacts":          {"id", "name", "source_json", "host_id", "policy_id", "storage_id", "path", "format", "size", "checksum", "created_at", "expires_at", "state", "verification", "manifest_version", "metadata_json", "locked", "lock_owner", "lock_acquired_at"},
	"v88_backup_policies":           {"id", "name", "source_json", "storage_id", "schedule", "cron", "retention_count", "max_age_days", "enabled", "created_at", "updated_at"},
	"v88_backup_jobs":               {"id", "user_id", "task_id", "artifact_id", "source_json", "storage_id", "policy_id", "plan_id", "state", "progress", "cancellable", "attempt", "retry_of", "idempotency_key", "payload_json", "created_at", "updated_at"},
	"v88_restore_jobs":              {"id", "artifact_id", "safety_artifact_id", "task_id", "plan_id", "target_path", "target_database", "state", "progress", "cancellable", "error", "created_at", "updated_at", "reliability_json"},
	"app_templates":                 {"id", "slug", "name", "description", "category", "publisher", "official", "runtime_type", "metadata_json", "created_at", "updated_at"},
	"app_template_versions":         {"template_id", "version", "release_notes", "deployment_id", "created_at"},
	"app_instances":                 {"id", "template_id", "template_version", "name", "host_id", "deployment_task_id", "status", "runtime_type", "compose_project", "compose_file", "ports_json", "volumes_json", "health_status", "health_reason", "health_checked_at", "created_at", "updated_at"},
	"app_instance_configs":          {"instance_id", "key", "value_json", "is_secret", "updated_at"},
	"app_instance_secrets":          {"instance_id", "key", "ciphertext", "updated_at"},
	"app_deployments":               {"id", "instance_id", "task_id", "operation", "from_version", "to_version", "status", "error", "created_at", "updated_at"},
	"app_operation_leases":          {"instance_id", "owner", "operation", "version", "lease_until", "updated_at"},
	"vmlab_capacity":                {"id", "cpu_total", "cpu_host_reserve", "cpu_committed", "memory_total_bytes", "memory_host_reserve_bytes", "memory_committed_bytes", "disk_total_bytes", "disk_host_reserve_bytes", "disk_committed_bytes", "measured_at", "updated_at"},
	// PostgreSQL-only tables (no SQLite source); listed so the schema contract
	// knows their columns.
	"v88_backup_offsite_targets": {"id", "name", "kind", "config", "secret", "enabled", "last_check_at", "last_error", "created_at", "updated_at"},
	"v88_backup_offsite_copies":  {"id", "target_id", "kind", "ref", "name", "remote_key", "size", "encrypted", "state", "attempts", "error", "created_at", "updated_at", "uploaded_at", "next_attempt_at"},
	"alert_hub_events":           {"id", "source", "key", "level", "title", "text", "host_id", "state", "count", "first_at", "last_at", "resolved_at", "notified_at", "silenced", "suppressed", "ack_by", "ack_at"},
	"alert_hub_silences":         {"id", "name", "spec", "starts_at", "ends_at", "enabled", "created_by", "created_at", "updated_at"},
	"vmlab_images":               {"id", "distribution", "version", "architecture", "format", "source_url", "sha256", "minimum_disk_bytes", "seed_format", "state", "bytes_downloaded", "bytes_total", "cached_path", "verified_at", "created_at", "updated_at"},
	"vmlab_networks":             {"id", "cidr", "gateway", "pool_start", "pool_end", "state", "domain_name", "last_checked_at", "check_reason", "created_at", "updated_at"},
	"vmlab_instances":            {"id", "user_id", "host_id", "task_id", "name", "image_id", "vcpu", "memory_bytes", "disk_bytes", "network_id", "ipv4", "credential_id", "username", "ssh_host_key", "ssh_host_key_private_enc", "state", "reason", "idempotency_key", "config_hash", "config_json", "created_at", "updated_at"},
	"vmlab_ip_leases":            {"network_id", "address", "instance_id", "state", "created_at"},
	"vmlab_disks":                {"id", "instance_id", "kind", "label", "format", "logical_bytes", "path_key", "backing_image_id", "state", "retained", "created_at", "updated_at"},
	"vmlab_operations":           {"id", "instance_id", "task_id", "operation", "idempotency_key", "phase", "checkpoint", "state", "payload_json", "reason", "created_at", "updated_at"},
}

// OpenSQLiteSource opens the historical database read-only. No migration
// path writes to this handle, and the source file is never deleted or renamed.
func OpenSQLiteSource(path string) (*sql.DB, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, errors.New("SQLite source path is required")
	}
	db, err := sql.Open("sqlite", path+"?_pragma=foreign_keys(1)&mode=ro")
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open SQLite source: %w", err)
	}
	return db, nil
}

func MigrateSQLite(ctx context.Context, source *sql.DB, pool *pgxpool.Pool, sourceLabel string) (report MigrationReport, err error) {
	report.StartedAt = time.Now().UTC()
	report.Source = sourceLabel
	if source == nil || pool == nil {
		err = errors.New("source and PostgreSQL pool are required")
		report.Error = err.Error()
		report.FinishedAt = time.Now().UTC()
		return report, err
	}
	beforeDigest, digestErr := sourceDigest(sourceLabel)
	if digestErr != nil {
		report.Error = digestErr.Error()
		report.FinishedAt = time.Now().UTC()
		return report, digestErr
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		report.Error = err.Error()
		report.FinishedAt = time.Now().UTC()
		return report, err
	}
	defer func() {
		if rollbackErr := tx.Rollback(ctx); err == nil && rollbackErr != nil && !errors.Is(rollbackErr, pgx.ErrTxClosed) {
			err = rollbackErr
			report.Error = rollbackErr.Error()
		}
	}()
	for _, table := range CoreTableOrder {
		item, copyErr := migrateTable(ctx, source, tx, table)
		report.Tables = append(report.Tables, item)
		if copyErr != nil {
			err = copyErr
			report.Error = copyErr.Error()
			report.FinishedAt = time.Now().UTC()
			return report, err
		}
		if item.SourceRows > 0 && item.Verified {
			if ownershipColumnCount(table) > 0 {
				if ownershipErr := verifyOwnership(ctx, tx, table); ownershipErr != nil {
					err = ownershipErr
					report.Error = ownershipErr.Error()
					report.FinishedAt = time.Now().UTC()
					return report, err
				}
				report.OwnershipChecks++
			}
		}
	}
	if beforeDigest != "" {
		afterDigest, digestErr := sourceDigest(sourceLabel)
		if digestErr != nil {
			err = digestErr
			report.Error = digestErr.Error()
			report.FinishedAt = time.Now().UTC()
			return report, err
		}
		if afterDigest != beforeDigest {
			report.SourceMutated = true
			err = errors.New("SQLite source changed during migration")
			report.Error = err.Error()
			report.FinishedAt = time.Now().UTC()
			return report, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		report.Error = err.Error()
		report.FinishedAt = time.Now().UTC()
		return report, err
	}
	report.Committed = true
	// Copying explicit numeric ids does not advance serial generators.
	if _, repairErr := RepairImportedSequences(ctx, pool, CoreTableOrder); repairErr != nil {
		report.Error = "data import committed but serial generators need maintenance: " + repairErr.Error()
		report.FinishedAt = time.Now().UTC()
		return report, errors.New(report.Error)
	}
	report.SourceMutated = false
	report.FinishedAt = time.Now().UTC()
	return report, nil
}

func sourceDigest(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func migrateTable(ctx context.Context, source *sql.DB, tx pgx.Tx, table string) (TableMigration, error) {
	result := TableMigration{Table: table}
	if !identifierPattern.MatchString(table) {
		return result, fmt.Errorf("unsafe table identifier %q", table)
	}
	var targetName sql.NullString
	if err := tx.QueryRow(ctx, `SELECT to_regclass($1)`, table).Scan(&targetName); err != nil {
		return result, fmt.Errorf("check PostgreSQL table %s: %w", table, err)
	}
	if !targetName.Valid {
		return result, fmt.Errorf("PostgreSQL target table %s is missing from the bootstrap schema", table)
	}
	var exists string
	if err := source.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
		result.Skipped = true
		result.Verified = true
		return result, nil
	} else if err != nil {
		return result, err
	}
	sourceColumns, err := sqliteColumns(ctx, source, table)
	if err != nil {
		return result, err
	}
	columns := intersectColumns(migrationColumns[table], sourceColumns)
	if len(columns) == 0 {
		result.Skipped = true
		result.Verified = true
		return result, nil
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM `+table).Scan(&result.TargetRowsBefore); err != nil {
		return result, fmt.Errorf("count PostgreSQL target %s: %w", table, err)
	}
	rows, err := source.QueryContext(ctx, `SELECT `+joinIdentifiers(columns)+` FROM `+table)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	placeholders := make([]string, len(columns))
	for i := range columns {
		placeholders[i] = fmt.Sprintf("$%d", i+1)
	}
	insert := `INSERT INTO ` + table + ` (` + joinIdentifiers(columns) + `) VALUES (` + strings.Join(placeholders, ",") + `) ON CONFLICT DO NOTHING`
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for i := range values {
			pointers[i] = &values[i]
		}
		if err := rows.Scan(pointers...); err != nil {
			return result, err
		}
		result.SourceRows++
		omit, reason, omitErr := shouldOmitHistoricalOrphan(ctx, tx, table, columns, values, time.Now().UTC())
		if omitErr != nil {
			return result, fmt.Errorf("check historical %s row: %w", table, omitErr)
		}
		if omit {
			result.OmittedRows++
			result.OmissionReason = reason
			continue
		}
		for i, column := range columns {
			values[i] = normalizeValue(column, values[i])
		}
		commandTag, err := tx.Exec(ctx, insert, values...)
		if err != nil {
			return result, fmt.Errorf("migrate %s: %w", table, err)
		}
		if commandTag.RowsAffected() == 1 {
			result.InsertedRows++
		} else {
			result.Conflicts++
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM `+table).Scan(&result.TargetRowsAfter); err != nil {
		return result, err
	}
	result.TargetRows = result.TargetRowsAfter
	result.Verified = result.InsertedRows+result.Conflicts+result.OmittedRows == result.SourceRows && result.TargetRowsAfter == result.TargetRowsBefore+result.InsertedRows
	if !result.Verified {
		return result, fmt.Errorf("migration verification failed for %s: source=%d inserted=%d conflicts=%d omitted=%d targetBefore=%d targetAfter=%d", table, result.SourceRows, result.InsertedRows, result.Conflicts, result.OmittedRows, result.TargetRowsBefore, result.TargetRowsAfter)
	}
	return result, nil
}

const staleOrphanEnrollmentOmissionReason = "expired_or_consumed_enrollment_with_deleted_creator"
const historicalHealthCheckOmissionReason = "health_check_with_deleted_user_or_host"

func shouldOmitHistoricalOrphan(ctx context.Context, tx pgx.Tx, table string, columns []string, values []any, now time.Time) (bool, string, error) {
	switch table {
	case "agent_enrollments":
		return shouldOmitStaleOrphanEnrollment(ctx, tx, columns, values, now)
	case "health_checks":
		return shouldOmitOrphanHealthCheck(ctx, tx, columns, values)
	default:
		return false, "", nil
	}
}

func shouldOmitStaleOrphanEnrollment(ctx context.Context, tx pgx.Tx, columns []string, values []any, now time.Time) (bool, string, error) {
	indexes := make(map[string]int, len(columns))
	for i, column := range columns {
		indexes[column] = i
	}
	creatorIndex, hasCreator := indexes["created_by"]
	expiresIndex, hasExpiry := indexes["expires_at"]
	usedIndex, hasUsed := indexes["used_at"]
	if !hasCreator || !hasExpiry || !hasUsed || creatorIndex >= len(values) || expiresIndex >= len(values) || usedIndex >= len(values) || values[creatorIndex] == nil {
		return false, "", nil
	}
	creator := strings.TrimSpace(fmt.Sprint(values[creatorIndex]))
	if creator == "" {
		return false, "", nil
	}
	var creatorExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1)`, creator).Scan(&creatorExists); err != nil {
		return false, "", err
	}
	omit, reason := shouldOmitStaleOrphanEnrollmentRow(columns, values, creatorExists, now)
	return omit, reason, nil
}

func shouldOmitOrphanHealthCheck(ctx context.Context, tx pgx.Tx, columns []string, values []any) (bool, string, error) {
	indexes := make(map[string]int, len(columns))
	for i, column := range columns {
		indexes[column] = i
	}
	userIndex, hasUser := indexes["user_id"]
	hostIndex, hasHost := indexes["host_id"]
	if !hasUser || !hasHost || userIndex >= len(values) || hostIndex >= len(values) || values[userIndex] == nil || values[hostIndex] == nil {
		return false, "", nil
	}
	var userExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM users WHERE id=$1)`, fmt.Sprint(values[userIndex])).Scan(&userExists); err != nil {
		return false, "", err
	}
	if !userExists {
		return true, historicalHealthCheckOmissionReason, nil
	}
	var hostExists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM hosts WHERE id=$1)`, fmt.Sprint(values[hostIndex])).Scan(&hostExists); err != nil {
		return false, "", err
	}
	omit, reason := shouldOmitOrphanHealthCheckRow(userExists, hostExists)
	return omit, reason, nil
}

func shouldOmitOrphanHealthCheckRow(userExists, hostExists bool) (bool, string) {
	if !userExists || !hostExists {
		return true, historicalHealthCheckOmissionReason
	}
	return false, ""
}

func shouldOmitStaleOrphanEnrollmentRow(columns []string, values []any, creatorExists bool, now time.Time) (bool, string) {
	if creatorExists {
		return false, ""
	}
	indexes := make(map[string]int, len(columns))
	for i, column := range columns {
		indexes[column] = i
	}
	expiresIndex, hasExpiry := indexes["expires_at"]
	usedIndex, hasUsed := indexes["used_at"]
	if !hasExpiry || !hasUsed || expiresIndex >= len(values) || usedIndex >= len(values) {
		return false, ""
	}
	used := normalizeValue("used_at", values[usedIndex])
	if used != nil && strings.TrimSpace(fmt.Sprint(used)) != "" {
		return true, staleOrphanEnrollmentOmissionReason
	}
	expires, ok := normalizeValue("expires_at", values[expiresIndex]).(time.Time)
	if ok && !expires.After(now) {
		return true, staleOrphanEnrollmentOmissionReason
	}
	return false, ""
}

func sqliteColumns(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			return nil, err
		}
		result[name] = true
	}
	return result, rows.Err()
}

func intersectColumns(expected []string, available map[string]bool) []string {
	result := make([]string, 0, len(expected))
	for _, item := range expected {
		if available[item] {
			result = append(result, item)
		}
	}
	return result
}

func joinIdentifiers(values []string) string {
	for _, value := range values {
		if !identifierPattern.MatchString(value) {
			panic("unsafe SQL identifier")
		}
	}
	return strings.Join(values, ",")
}

func normalizeValue(column string, value any) any {
	if value == nil {
		return nil
	}
	// The monitoring history contract stores captured_at as Unix seconds in
	// both SQLite and PostgreSQL (BIGINT), unlike the other *_at columns.
	if column == "captured_at" {
		return value
	}
	if isBooleanColumn(column) {
		switch number := value.(type) {
		case int64:
			return number != 0
		case int:
			return number != 0
		}
	}
	if isJSONColumn(column) {
		if text, ok := value.(string); ok {
			text = strings.TrimSpace(text)
			if text == "" {
				if isStringArrayJSONColumn(column) || strings.Contains(column, "steps") || strings.Contains(column, "ports") || strings.Contains(column, "volumes") || strings.Contains(column, "features") {
					return "[]"
				}
				return "{}"
			}
			if json.Valid([]byte(text)) {
				return text
			}
			if isStringArrayJSONColumn(column) {
				items := strings.Split(text, ",")
				normalized := make([]string, 0, len(items))
				for _, item := range items {
					if item = strings.TrimSpace(item); item != "" {
						normalized = append(normalized, item)
					}
				}
				encoded, err := json.Marshal(normalized)
				if err == nil {
					return string(encoded)
				}
			}
		}
	}
	if isTimestampColumn(column) {
		switch timestamp := value.(type) {
		case int64:
			return time.Unix(timestamp, 0).UTC()
		case int:
			return time.Unix(int64(timestamp), 0).UTC()
		case float64:
			if parsed, ok := unixSeconds(timestamp); ok {
				return parsed
			}
		case string:
			text := strings.TrimSpace(timestamp)
			if strings.TrimSpace(text) == "" {
				return nil
			}
			for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02 15:04:05.999999999-07:00", "2006-01-02 15:04:05"} {
				if parsed, err := time.Parse(layout, text); err == nil {
					return parsed
				}
			}
			if seconds, err := strconv.ParseFloat(text, 64); err == nil {
				if parsed, ok := unixSeconds(seconds); ok {
					return parsed
				}
			}
		}
	}
	return value
}

func unixSeconds(seconds float64) (time.Time, bool) {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < float64(math.MinInt64) || seconds >= float64(math.MaxInt64) {
		return time.Time{}, false
	}
	whole, fraction := math.Modf(seconds)
	return time.Unix(int64(whole), int64(math.Round(fraction*1e9))).UTC(), true
}

func isJSONColumn(column string) bool {
	if strings.HasSuffix(column, "_json") {
		return true
	}
	switch column {
	case "payload", "metadata", "pre_state", "applied_steps", "rollback_steps", "actions", "manifest", "features", "capabilities", "permissions", "mcp_tools", "contract_json":
		return true
	default:
		return false
	}
}

func isStringArrayJSONColumn(column string) bool {
	switch column {
	case "capabilities", "features", "permissions":
		return true
	default:
		return false
	}
}

func isTimestampColumn(column string) bool {
	return strings.HasSuffix(column, "_at") || column == "lease_until"
}

func ownershipColumnCount(table string) int {
	switch table {
	case "users", "tasks", "notifications", "ai_conversations", "ai_conversation_summaries", "ai_messages", "ai_usage_records", "ai_memory_entries", "ai_tool_runs", "ai_execution_plans", "user_host_access", "user_host_permissions", "sessions", "provider_capability_overrides", "software_tasks", "deployment_tasks", "health_checks", "automation_runs", "v88_backup_jobs", "vmlab_instances":
		return 1
	default:
		return 0
	}
}

var ownershipQueries = map[string]string{
	"user_host_access":              `SELECT COUNT(*) FROM user_host_access a LEFT JOIN users u ON u.id=a.user_id LEFT JOIN hosts h ON h.id=a.host_id WHERE u.id IS NULL OR h.id IS NULL`,
	"user_host_permissions":         `SELECT COUNT(*) FROM user_host_permissions a LEFT JOIN users u ON u.id=a.user_id LEFT JOIN hosts h ON h.id=a.host_id WHERE u.id IS NULL OR h.id IS NULL`,
	"sessions":                      `SELECT COUNT(*) FROM sessions s LEFT JOIN users u ON u.id=s.user_id WHERE u.id IS NULL`,
	"tasks":                         `SELECT COUNT(*) FROM tasks t LEFT JOIN users u ON u.id=t.user_id WHERE u.id IS NULL`,
	"notifications":                 `SELECT COUNT(*) FROM notifications n LEFT JOIN users u ON u.id=n.user_id WHERE u.id IS NULL`,
	"ai_conversations":              `SELECT COUNT(*) FROM ai_conversations c LEFT JOIN users u ON u.id=c.user_id WHERE u.id IS NULL`,
	"ai_conversation_summaries":     `SELECT COUNT(*) FROM ai_conversation_summaries s LEFT JOIN users u ON u.id=s.user_id LEFT JOIN ai_conversations c ON c.id=s.conversation_id WHERE u.id IS NULL OR c.id IS NULL`,
	"ai_messages":                   `SELECT COUNT(*) FROM ai_messages m LEFT JOIN ai_conversations c ON c.id=m.conversation_id WHERE c.id IS NULL`,
	"ai_usage_records":              `SELECT COUNT(*) FROM ai_usage_records r LEFT JOIN users u ON u.id=r.user_id WHERE u.id IS NULL`,
	"ai_memory_entries":             `SELECT COUNT(*) FROM ai_memory_entries m LEFT JOIN users u ON u.id=m.user_id WHERE u.id IS NULL`,
	"ai_tool_runs":                  `SELECT COUNT(*) FROM ai_tool_runs r LEFT JOIN users u ON u.id=r.user_id WHERE u.id IS NULL`,
	"ai_execution_plans":            `SELECT COUNT(*) FROM ai_execution_plans p LEFT JOIN users u ON u.id=p.user_id WHERE u.id IS NULL`,
	"provider_capability_overrides": `SELECT COUNT(*) FROM provider_capability_overrides r LEFT JOIN users u ON u.id=r.created_by WHERE u.id IS NULL`,
	"software_tasks":                `SELECT COUNT(*) FROM software_tasks t LEFT JOIN users u ON u.id=t.user_id LEFT JOIN hosts h ON h.id=t.host_id WHERE u.id IS NULL OR h.id IS NULL`,
	"deployment_tasks":              `SELECT COUNT(*) FROM deployment_tasks t LEFT JOIN users u ON u.id=t.user_id LEFT JOIN hosts h ON h.id=t.host_id WHERE u.id IS NULL OR h.id IS NULL`,
	"health_checks":                 `SELECT COUNT(*) FROM health_checks h LEFT JOIN users u ON u.id=h.user_id LEFT JOIN hosts host ON host.id=h.host_id WHERE u.id IS NULL OR host.id IS NULL`,
	"automation_runs":               `SELECT COUNT(*) FROM automation_runs r LEFT JOIN users u ON u.id=r.user_id WHERE u.id IS NULL`,
	"v88_backup_jobs":               `SELECT COUNT(*) FROM v88_backup_jobs j LEFT JOIN users u ON u.id=j.user_id WHERE u.id IS NULL`,
	"vmlab_instances":               `SELECT COUNT(*) FROM vmlab_instances vm LEFT JOIN users u ON u.id=vm.user_id LEFT JOIN tasks t ON t.id=vm.task_id LEFT JOIN credentials c ON c.id=vm.credential_id LEFT JOIN vmlab_images i ON i.id=vm.image_id LEFT JOIN vmlab_networks n ON n.id=vm.network_id WHERE u.id IS NULL OR t.id IS NULL OR c.id IS NULL OR i.id IS NULL OR n.id IS NULL`,
}

func verifyOwnership(ctx context.Context, tx pgx.Tx, table string) error {
	query, ok := ownershipQueries[table]
	if !ok {
		return nil
	}
	var orphaned int
	if err := tx.QueryRow(ctx, query).Scan(&orphaned); err != nil {
		return fmt.Errorf("verify ownership for %s: %w", table, err)
	}
	if orphaned != 0 {
		return fmt.Errorf("ownership verification failed for %s: %d orphaned rows", table, orphaned)
	}
	return nil
}
