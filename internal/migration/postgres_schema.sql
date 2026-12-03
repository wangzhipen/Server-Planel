-- Server Panel V1.1 PostgreSQL business schema bootstrap.
-- This file is applied by cmd/panel-migrate through pgx. SQLite remains
-- migration/fixture-only; the panel runtime must switch all repositories to
-- this schema before PANEL_DATABASE_URL is enabled in production.
BEGIN;
CREATE TABLE IF NOT EXISTS users (id text PRIMARY KEY, username text NOT NULL UNIQUE, role text NOT NULL, password_salt text NOT NULL, password_hash text NOT NULL, enabled boolean NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (token_hash text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, selected_host_id text, expires_at timestamptz NOT NULL, created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS credentials (id text PRIMARY KEY, name text NOT NULL, type text NOT NULL, username text NOT NULL, encrypted_password text, encrypted_private_key text, encryption_version integer NOT NULL, owner_id text, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
ALTER TABLE credentials ADD COLUMN IF NOT EXISTS owner_id text;
DO $$ BEGIN
 IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='credentials_owner_id_fkey' AND conrelid='credentials'::regclass) THEN
  ALTER TABLE credentials ADD CONSTRAINT credentials_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users(id) ON DELETE RESTRICT;
 END IF;
END $$;
CREATE INDEX IF NOT EXISTS credentials_owner_id ON credentials(owner_id);
CREATE TABLE IF NOT EXISTS hosts (id text PRIMARY KEY, name text NOT NULL, address text NOT NULL, ssh_port integer NOT NULL, rdp_port integer NOT NULL, os text NOT NULL, environment text NOT NULL, monitor_type text NOT NULL, connection_mode text NOT NULL, credential_id text REFERENCES credentials(id), enabled boolean NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS user_host_access (user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, created_at timestamptz NOT NULL, PRIMARY KEY(user_id,host_id));
-- V1.1 user-management uses the richer grant table. Keep the legacy access
-- table above for migration compatibility, but create the runtime table here
-- so host deletion and member grants never depend on an absent relation.
CREATE TABLE IF NOT EXISTS user_host_permissions (id bigserial PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, created_at timestamptz NOT NULL, UNIQUE(user_id,host_id));
CREATE TABLE IF NOT EXISTS tasks (id text PRIMARY KEY, user_id text NOT NULL, source text NOT NULL, source_id text NOT NULL DEFAULT '', host_id text NOT NULL DEFAULT '', name text NOT NULL, status text NOT NULL, progress integer NOT NULL DEFAULT 0, attempt integer NOT NULL DEFAULT 1, retry_of text NOT NULL DEFAULT '', cancel_requested boolean NOT NULL DEFAULT false, lease_owner text NOT NULL DEFAULT '', lease_expires_at timestamptz, message text NOT NULL DEFAULT '', error_message text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, started_at timestamptz, finished_at timestamptz);
-- Background work owns tasks under a service identity (backup-scheduler, aiops-auto) with no users row.
ALTER TABLE tasks DROP CONSTRAINT IF EXISTS tasks_user_id_fkey;
CREATE TABLE IF NOT EXISTS task_stages (task_id text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE, sequence integer NOT NULL, name text NOT NULL, status text NOT NULL, progress integer NOT NULL DEFAULT 0, message text NOT NULL DEFAULT '', started_at timestamptz, finished_at timestamptz, PRIMARY KEY(task_id,sequence));
CREATE TABLE IF NOT EXISTS task_events (id bigserial PRIMARY KEY, task_id text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE, event_type text NOT NULL, payload jsonb NOT NULL DEFAULT '{}'::jsonb, created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS audit_events (id text PRIMARY KEY, user_id text NOT NULL, username text NOT NULL, role text NOT NULL, action text NOT NULL, host_id text, target text NOT NULL DEFAULT '', outcome text NOT NULL, message text NOT NULL DEFAULT '', provider_id text, model text, started_at timestamptz, completed_at timestamptz, created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS notifications (id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, kind text NOT NULL, title text NOT NULL, body text NOT NULL, read_at timestamptz, created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS ai_conversations (id text PRIMARY KEY, title text NOT NULL, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, default_host_id text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS ai_messages (id text PRIMARY KEY, conversation_id text NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE, role text NOT NULL, content text NOT NULL, model text NOT NULL DEFAULT '', provider_id text NOT NULL DEFAULT '', host_id text NOT NULL DEFAULT '', context_type text NOT NULL DEFAULT '', created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS ai_usage_records (id text PRIMARY KEY, conversation_id text, message_id text, provider_id text NOT NULL DEFAULT '', model text NOT NULL DEFAULT '', prompt_tokens bigint, completion_tokens bigint, total_tokens bigint, latency_ms bigint, streaming boolean NOT NULL DEFAULT false, success boolean NOT NULL DEFAULT false, error_code text NOT NULL DEFAULT '', user_id text NOT NULL REFERENCES users(id), created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS ai_memory_entries (id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, scope text NOT NULL, scope_id text NOT NULL DEFAULT '', memory_type text NOT NULL DEFAULT 'fact', host_id text NOT NULL DEFAULT '', project_id text NOT NULL DEFAULT '', task_id text NOT NULL DEFAULT '', memory_key text NOT NULL, value text NOT NULL, source_type text NOT NULL DEFAULT 'user_explicit', source_id text NOT NULL DEFAULT '', importance numeric NOT NULL DEFAULT 0.5, confidence numeric NOT NULL DEFAULT 1, evidence_class text NOT NULL DEFAULT 'observed', expires_at timestamptz, last_used_at timestamptz, deleted_at timestamptz, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, UNIQUE(user_id,scope,scope_id,host_id,project_id,task_id,memory_key));
CREATE TABLE IF NOT EXISTS ai_tool_runs (id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, host_id text NOT NULL DEFAULT '', conversation_id text NOT NULL DEFAULT '', tool_name text NOT NULL, status text NOT NULL, request_id text NOT NULL DEFAULT '', started_at timestamptz NOT NULL, finished_at timestamptz, error_code text NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS ai_execution_plans (plan_id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, state text NOT NULL, version integer NOT NULL, digest text NOT NULL, expires_at timestamptz NOT NULL, payload jsonb NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS ai_execution_plans_user_updated ON ai_execution_plans(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_execution_plans_expiry ON ai_execution_plans(expires_at);
CREATE TABLE IF NOT EXISTS ai_knowledge (id text PRIMARY KEY, problem text NOT NULL, solution text NOT NULL, analysis text NOT NULL, created_at timestamptz NOT NULL);
ALTER TABLE ai_knowledge ADD COLUMN IF NOT EXISTS confirmed boolean NOT NULL DEFAULT false;
CREATE TABLE IF NOT EXISTS software_catalog_items (id text PRIMARY KEY, name text NOT NULL, category text NOT NULL DEFAULT '', description text NOT NULL DEFAULT '', status text NOT NULL, manifest_json jsonb NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS software_catalog_versions (catalog_id text NOT NULL REFERENCES software_catalog_items(id) ON DELETE CASCADE, version text NOT NULL, channel text NOT NULL DEFAULT 'stable', status text NOT NULL, manifest_json jsonb NOT NULL, updated_at timestamptz NOT NULL, PRIMARY KEY(catalog_id,version));
CREATE TABLE IF NOT EXISTS software_dependencies (catalog_id text NOT NULL REFERENCES software_catalog_items(id) ON DELETE CASCADE, version text NOT NULL DEFAULT '', dependency_id text NOT NULL, constraint_text text NOT NULL DEFAULT '', optional boolean NOT NULL DEFAULT false, PRIMARY KEY(catalog_id,version,dependency_id));
CREATE TABLE IF NOT EXISTS software_artifacts (id text PRIMARY KEY, catalog_id text NOT NULL REFERENCES software_catalog_items(id) ON DELETE CASCADE, version text NOT NULL, os text NOT NULL, architecture text NOT NULL, url text NOT NULL, sha256 text NOT NULL, size_bytes bigint NOT NULL DEFAULT 0, mirror_id text NOT NULL DEFAULT '', created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS software_mirrors (id text PRIMARY KEY, name text NOT NULL, url text NOT NULL, region text NOT NULL DEFAULT '', priority integer NOT NULL DEFAULT 100, enabled boolean NOT NULL DEFAULT true, health text NOT NULL DEFAULT 'unknown', updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS software_blueprints (id text PRIMARY KEY, name text NOT NULL, kind text NOT NULL, version text NOT NULL, manifest_json jsonb NOT NULL, status text NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS backups (id text PRIMARY KEY, kind text NOT NULL, name text NOT NULL, path text NOT NULL, sha256 text NOT NULL, size bigint NOT NULL, created_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS database_backups (id text PRIMARY KEY, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, engine text NOT NULL, database_name text NOT NULL, path text NOT NULL, sha256 text NOT NULL, created_at timestamptz NOT NULL);
CREATE INDEX IF NOT EXISTS database_backups_host_created ON database_backups(host_id, created_at DESC);
CREATE TABLE IF NOT EXISTS settings (key text PRIMARY KEY, value text NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS prometheus_configs (id text PRIMARY KEY, mode text NOT NULL, url text NOT NULL, config_json jsonb NOT NULL, enabled boolean NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS alert_rules (id text PRIMARY KEY, name text NOT NULL, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, metric text NOT NULL, operator text NOT NULL, threshold numeric NOT NULL, severity text NOT NULL, enabled boolean NOT NULL DEFAULT true, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL);
CREATE TABLE IF NOT EXISTS schema_version (version integer PRIMARY KEY, applied_at timestamptz NOT NULL);
ALTER TABLE ai_messages ADD COLUMN IF NOT EXISTS images_json text NOT NULL DEFAULT '[]';
INSERT INTO schema_version(version, applied_at) VALUES (28, now()) ON CONFLICT (version) DO NOTHING;
COMMIT;


-- V1.1 runtime expansion: tables and invariants required by all active modules.
BEGIN;
-- The plugin table is referenced by the compatibility columns below.  Keep
-- its base definition before those ALTER statements so a fresh PostgreSQL
-- database can apply the schema in one transaction.
CREATE TABLE IF NOT EXISTS plugins (
 id text PRIMARY KEY, name text NOT NULL, version text NOT NULL, author text NOT NULL DEFAULT '',
 description text NOT NULL DEFAULT '', dependencies text NOT NULL DEFAULT '', source text NOT NULL DEFAULT '',
 enabled boolean NOT NULL, built_in boolean NOT NULL, installed boolean NOT NULL DEFAULT true, updated_at timestamptz NOT NULL
);
ALTER TABLE users ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'active';
ALTER TABLE users ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_reset_required boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_reset_expires_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_at timestamptz;
ALTER TABLE hosts ADD COLUMN IF NOT EXISTS migration_source_id text;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS source_id text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS host_id text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS attempt integer NOT NULL DEFAULT 1;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS retry_of text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS cancel_requested boolean NOT NULL DEFAULT false;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS message text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS error_message text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS started_at timestamptz;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS finished_at timestamptz;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS lease_owner text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS lease_expires_at timestamptz;
ALTER TABLE task_events ADD COLUMN IF NOT EXISTS payload jsonb NOT NULL DEFAULT '{}'::jsonb;
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS duration_seconds integer NOT NULL DEFAULT 0;
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS recovery_duration_seconds integer NOT NULL DEFAULT 0;
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS cooldown_seconds integer NOT NULL DEFAULT 0;
ALTER TABLE alert_rules ADD COLUMN IF NOT EXISTS channel_id text;
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS type text NOT NULL DEFAULT '';
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS frontend boolean NOT NULL DEFAULT false;
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS backend boolean NOT NULL DEFAULT false;
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS capabilities jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS permissions jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS mcp_tools jsonb NOT NULL DEFAULT '[]'::jsonb;
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'installed';
ALTER TABLE plugins ADD COLUMN IF NOT EXISTS contract_json jsonb NOT NULL DEFAULT '{}'::jsonb;

CREATE TABLE IF NOT EXISTS host_groups (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, description text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS host_group_bindings (
 host_id text PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE,
 group_id text NOT NULL REFERENCES host_groups(id) ON DELETE CASCADE, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS host_tags (
 id text PRIMARY KEY, name text NOT NULL UNIQUE, color text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS host_tag_bindings (
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
 tag_id text NOT NULL REFERENCES host_tags(id) ON DELETE CASCADE, updated_at timestamptz NOT NULL,
 PRIMARY KEY(host_id, tag_id)
);
CREATE TABLE IF NOT EXISTS host_inventory (
 id text PRIMARY KEY, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
 category text NOT NULL, key text NOT NULL, value text NOT NULL, updated_at timestamptz NOT NULL,
 UNIQUE(host_id, category, key)
);
CREATE TABLE IF NOT EXISTS docker_hosts (
 id text PRIMARY KEY, host_id text NOT NULL UNIQUE REFERENCES hosts(id) ON DELETE CASCADE,
 docker_version text NOT NULL DEFAULT '', compose_version text NOT NULL DEFAULT '',
 access_mode text NOT NULL DEFAULT '', installed boolean NOT NULL DEFAULT false,
 running boolean NOT NULL DEFAULT false, status text NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS docker_containers (
 id text PRIMARY KEY, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
 container_id text NOT NULL, name text NOT NULL, image text NOT NULL, status text NOT NULL,
 ports text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, UNIQUE(host_id, container_id)
);
CREATE TABLE IF NOT EXISTS docker_images (
 id text PRIMARY KEY, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
 image_id text NOT NULL, repository text NOT NULL, tag text NOT NULL, size text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, UNIQUE(host_id, image_id)
);
CREATE TABLE IF NOT EXISTS monitoring_samples (
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, captured_at bigint NOT NULL,
 cpu_usage double precision NOT NULL, memory_usage double precision NOT NULL, disk_usage double precision NOT NULL,
 disk_io_read double precision NOT NULL, disk_io_write double precision NOT NULL,
 network_receive double precision NOT NULL, network_transmit double precision NOT NULL,
 load_one double precision NOT NULL, process_count integer NOT NULL, PRIMARY KEY(host_id, captured_at)
);
CREATE TABLE IF NOT EXISTS monitoring_settings (
 id integer PRIMARY KEY CHECK(id=1), enabled boolean NOT NULL DEFAULT false,
 retention_days integer NOT NULL DEFAULT 15, prometheus_url text NOT NULL DEFAULT '',
 grafana_enabled boolean NOT NULL DEFAULT false, grafana_url text NOT NULL DEFAULT '',
 collection_mode text NOT NULL DEFAULT 'agent', updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS monitoring_components (
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, component text NOT NULL,
 state text NOT NULL, task_id text NOT NULL DEFAULT '', reason text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL, PRIMARY KEY(host_id, component)
);
CREATE TABLE IF NOT EXISTS monitoring_targets (
 host_id text PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE, endpoint text NOT NULL,
 collection_mode text NOT NULL, managed boolean NOT NULL DEFAULT true, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS monitoring_artifacts (
 id text PRIMARY KEY, component text NOT NULL, os text NOT NULL, architecture text NOT NULL,
 filename text NOT NULL, sha256 text NOT NULL, cache_path text NOT NULL,
 source_region text NOT NULL DEFAULT '', created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS agents (
 agent_id text PRIMARY KEY, host_id text NOT NULL UNIQUE REFERENCES hosts(id) ON DELETE CASCADE,
 credential_hash text, registration_hash text, registration_expires_at timestamptz,
 registration_used_at timestamptz, version text NOT NULL DEFAULT '', last_heartbeat_at timestamptz,
 status text NOT NULL DEFAULT 'waiting_registration', identity_json jsonb, latest_sample_json jsonb,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS agent_enrollments (
 token_hash text PRIMARY KEY, expires_at timestamptz NOT NULL, used_at timestamptz,
 created_by text NOT NULL REFERENCES users(id), created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS agent_assets (
 agent_id text PRIMARY KEY REFERENCES agents(agent_id) ON DELETE CASCADE, machine_id text NOT NULL UNIQUE,
 reported_ips_json jsonb NOT NULL DEFAULT '[]'::jsonb, observed_remote_ip text NOT NULL DEFAULT '',
 updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS transfer_tasks (
 id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 source_type text NOT NULL, source_host_id text REFERENCES hosts(id) ON DELETE SET NULL,
 source_path text NOT NULL, destination_type text NOT NULL,
 destination_host_id text REFERENCES hosts(id) ON DELETE SET NULL, destination_path text NOT NULL,
 size bigint NOT NULL DEFAULT 0, transferred bigint NOT NULL DEFAULT 0, checksum text NOT NULL DEFAULT '',
 status text NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS task_logs (
 id bigserial PRIMARY KEY, task_id text NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
 sequence integer NOT NULL, stream text NOT NULL, message text NOT NULL, created_at timestamptz NOT NULL,
 UNIQUE(task_id, sequence)
);
CREATE TABLE IF NOT EXISTS software_tasks (
 id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, host_name text NOT NULL, host_address text NOT NULL,
 operation text NOT NULL CHECK(operation IN ('install','upgrade','repair','uninstall')), software text NOT NULL, version text NOT NULL,
 target_dir text NOT NULL, status text NOT NULL CHECK(status IN ('pending','running','success','failed','cancelled')),
 phase text NOT NULL, progress integer NOT NULL DEFAULT 0, attempt integer NOT NULL DEFAULT 0,
 cancel_requested boolean NOT NULL DEFAULT false, exit_code integer, error_code text NOT NULL DEFAULT '',
 error_message text NOT NULL DEFAULT '', message text NOT NULL DEFAULT '', created_at timestamptz NOT NULL,
 started_at timestamptz, finished_at timestamptz, worker_heartbeat_at timestamptz
);
-- Upgrade existing schema-23 databases without changing task history.
ALTER TABLE software_tasks DROP CONSTRAINT IF EXISTS software_tasks_operation_check;
ALTER TABLE software_tasks ADD CONSTRAINT software_tasks_operation_check
 CHECK (operation IN ('install','upgrade','repair','uninstall'));
CREATE TABLE IF NOT EXISTS software_task_events (
 id bigserial PRIMARY KEY, task_id text NOT NULL REFERENCES software_tasks(id) ON DELETE CASCADE,
 event_type text NOT NULL, message text NOT NULL, created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS software_task_logs (
 task_id text NOT NULL REFERENCES software_tasks(id) ON DELETE CASCADE, sequence integer NOT NULL,
 stream text NOT NULL, message text NOT NULL, created_at timestamptz NOT NULL, PRIMARY KEY(task_id, sequence)
);
CREATE TABLE IF NOT EXISTS notification_read_state (
 user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 notification_id text NOT NULL,
 read_at timestamptz NOT NULL, PRIMARY KEY(user_id, notification_id)
);
-- Notification-page alerts are derived from task, deployment, backup, and
-- application state. Their stable IDs do not have rows in the legacy static
-- notifications table, so acknowledgements must be scoped only to the user.
ALTER TABLE notification_read_state
 DROP CONSTRAINT IF EXISTS notification_read_state_notification_id_fkey;
CREATE TABLE IF NOT EXISTS ai_providers (
 id text PRIMARY KEY, name text NOT NULL, kind text NOT NULL DEFAULT 'openai', base_url text NOT NULL,
 model text NOT NULL, reasoning boolean NOT NULL DEFAULT false, enabled boolean NOT NULL DEFAULT true,
 api_key_enc text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS provider_capabilities (
 provider text NOT NULL, model text NOT NULL, supports_chat boolean NOT NULL DEFAULT false,
 supports_tools boolean NOT NULL DEFAULT false, supports_stream boolean NOT NULL DEFAULT false,
 supports_json_mode boolean NOT NULL DEFAULT false, supports_vision boolean NOT NULL DEFAULT false,
 updated_at timestamptz NOT NULL, PRIMARY KEY(provider, model)
);
CREATE TABLE IF NOT EXISTS provider_capability_overrides (
 provider_id text NOT NULL, model text NOT NULL, supports_tools_override boolean NOT NULL,
 reason text NOT NULL, created_by text NOT NULL REFERENCES users(id), expires_at timestamptz NOT NULL,
 created_at timestamptz NOT NULL, PRIMARY KEY(provider_id, model)
);
CREATE TABLE IF NOT EXISTS deployments (
 id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, name text NOT NULL, status text NOT NULL,
 metadata jsonb NOT NULL DEFAULT '{}'::jsonb, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS deployment_steps (
 id text PRIMARY KEY, deployment_id text NOT NULL REFERENCES deployments(id) ON DELETE CASCADE,
 sequence integer NOT NULL, name text NOT NULL, status text NOT NULL, metadata jsonb NOT NULL DEFAULT '{}'::jsonb,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, UNIQUE(deployment_id, sequence)
);
CREATE TABLE IF NOT EXISTS deployment_tasks (
 id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, deployment_id text NOT NULL,
 deployment_name text NOT NULL, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE,
 application_instance_id text NOT NULL DEFAULT '', status text NOT NULL, phase text NOT NULL,
 progress integer NOT NULL DEFAULT 0, error text NOT NULL DEFAULT '', rollback_available boolean NOT NULL DEFAULT false,
 recovery_state text NOT NULL DEFAULT '', retry_of text NOT NULL DEFAULT '', attempt integer NOT NULL DEFAULT 0,
 pre_state jsonb NOT NULL DEFAULT '{}'::jsonb, applied_steps jsonb NOT NULL DEFAULT '[]'::jsonb,
 rollback_steps jsonb NOT NULL DEFAULT '[]'::jsonb, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS deployment_task_logs (
 id text PRIMARY KEY, task_id text NOT NULL REFERENCES deployment_tasks(id) ON DELETE CASCADE,
 phase text NOT NULL, message text NOT NULL, level text NOT NULL, created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS health_checks (
 id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, score integer NOT NULL,
 status text NOT NULL CHECK(status IN ('normal','warning','critical')), items_json jsonb NOT NULL DEFAULT '[]'::jsonb,
 created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS system_logs (
 id text PRIMARY KEY,
 source text NOT NULL,
 level text NOT NULL CHECK (level IN ('info','warn','error')),
 user_id text,
 host_id text,
 task_id text,
 message text NOT NULL,
 created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS system_logs_created ON system_logs(created_at DESC);
CREATE INDEX IF NOT EXISTS system_logs_host_created ON system_logs(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS system_logs_source_created ON system_logs(source, created_at DESC);
CREATE TABLE IF NOT EXISTS monitoring_configs (
 id text PRIMARY KEY, mode text NOT NULL, url text NOT NULL, config_json jsonb NOT NULL,
 enabled boolean NOT NULL DEFAULT true, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS alert_instances (
 id text PRIMARY KEY, rule_id text NOT NULL REFERENCES alert_rules(id) ON DELETE CASCADE,
 host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, mount_point text NOT NULL DEFAULT '',
 state text NOT NULL CHECK(state IN ('pending','firing','resolved')), host_name_snapshot text NOT NULL,
 host_address_snapshot text NOT NULL, rule_name_snapshot text NOT NULL, metric text NOT NULL, operator text NOT NULL,
 threshold numeric NOT NULL, severity text NOT NULL, first_observed_at timestamptz NOT NULL, fired_at timestamptz,
 last_observed_at timestamptz NOT NULL, normal_observed_at timestamptz, resolved_at timestamptz,
 resolved_reason text, current_value double precision NOT NULL DEFAULT 0, peak_value double precision NOT NULL DEFAULT 0,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS alert_active_instance_idx ON alert_instances(rule_id, host_id, mount_point) WHERE state IN ('pending','firing');
CREATE TABLE IF NOT EXISTS alert_events (
 id bigserial PRIMARY KEY, alert_instance_id text NOT NULL REFERENCES alert_instances(id) ON DELETE CASCADE,
 event_type text NOT NULL CHECK(event_type IN ('pending','firing','resolved')), message text NOT NULL,
 occurred_at timestamptz NOT NULL, created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS host_platform_snapshots (
 host_id text PRIMARY KEY REFERENCES hosts(id) ON DELETE CASCADE, distribution text NOT NULL DEFAULT '',
 distribution_version text NOT NULL DEFAULT '', architecture text NOT NULL DEFAULT '', package_manager text NOT NULL DEFAULT '',
 kernel text NOT NULL DEFAULT '', init_system text NOT NULL DEFAULT '', container_runtime text NOT NULL DEFAULT '',
 checked_at timestamptz NOT NULL, source text NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS licenses (
 id text PRIMARY KEY, version text NOT NULL, edition text NOT NULL DEFAULT 'community',
 features jsonb NOT NULL DEFAULT '[]'::jsonb, expires_at timestamptz NOT NULL, max_agents integer NOT NULL,
 max_users integer NOT NULL, issued_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS plugins (
 id text PRIMARY KEY, name text NOT NULL, version text NOT NULL, author text NOT NULL DEFAULT '',
 description text NOT NULL DEFAULT '', dependencies text NOT NULL DEFAULT '', source text NOT NULL DEFAULT '',
 enabled boolean NOT NULL, built_in boolean NOT NULL, installed boolean NOT NULL DEFAULT true, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS backup_policies (
 id text PRIMARY KEY, name text NOT NULL, kind text NOT NULL, frequency text NOT NULL,
 retention integer NOT NULL, storage text NOT NULL, target text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS mcp_connectors (
 id text PRIMARY KEY, name text NOT NULL, version text NOT NULL, type text NOT NULL, status text NOT NULL,
 manifest jsonb NOT NULL, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS automation_workflows (
 id text PRIMARY KEY, name text NOT NULL, trigger text NOT NULL CHECK(trigger IN ('manual','schedule')),
 schedule text NOT NULL DEFAULT '', actions jsonb NOT NULL, enabled boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS automation_runs (
 id text PRIMARY KEY, workflow_id text NOT NULL REFERENCES automation_workflows(id) ON DELETE CASCADE,
 user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 status text NOT NULL CHECK(status IN ('queued','running','success','failed','cancelled')),
 message text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, finished_at timestamptz
);
CREATE TABLE IF NOT EXISTS v88_backup_storage (
 id text PRIMARY KEY, name text NOT NULL, kind text NOT NULL, root text NOT NULL,
 enabled boolean NOT NULL DEFAULT true, created_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS v88_backup_artifacts (
 id text PRIMARY KEY, name text NOT NULL, source_json jsonb NOT NULL, host_id text NOT NULL DEFAULT '',
 policy_id text NOT NULL DEFAULT '', storage_id text NOT NULL, path text NOT NULL, format text NOT NULL,
 size bigint NOT NULL, checksum text NOT NULL, created_at timestamptz NOT NULL, expires_at timestamptz,
 state text NOT NULL, verification text NOT NULL, manifest_version text NOT NULL,
 metadata_json jsonb NOT NULL DEFAULT '{}'::jsonb, locked boolean NOT NULL DEFAULT false,
 lock_owner text NOT NULL DEFAULT '', lock_acquired_at timestamptz
);
CREATE TABLE IF NOT EXISTS v88_backup_policies (
 id text PRIMARY KEY, name text NOT NULL, source_json jsonb NOT NULL, storage_id text NOT NULL,
 schedule text NOT NULL, cron text NOT NULL DEFAULT '', retention_count integer NOT NULL,
 max_age_days integer NOT NULL DEFAULT 0, enabled boolean NOT NULL DEFAULT true,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS v88_backup_jobs (
 id text PRIMARY KEY, user_id text NOT NULL, task_id text NOT NULL,
 artifact_id text NOT NULL, source_json jsonb NOT NULL, storage_id text NOT NULL, policy_id text NOT NULL DEFAULT '',
 plan_id text NOT NULL, state text NOT NULL, progress integer NOT NULL DEFAULT 0,
 cancellable boolean NOT NULL DEFAULT false, attempt integer NOT NULL DEFAULT 1, retry_of text NOT NULL DEFAULT '',
 idempotency_key text NOT NULL DEFAULT '', payload_json jsonb NOT NULL DEFAULT '{}'::jsonb,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
-- Scheduled backups own their jobs under a service identity (backup-scheduler) with no users row.
ALTER TABLE v88_backup_jobs DROP CONSTRAINT IF EXISTS v88_backup_jobs_user_id_fkey;
CREATE UNIQUE INDEX IF NOT EXISTS v88_backup_jobs_idempotency_idx ON v88_backup_jobs(user_id, idempotency_key) WHERE idempotency_key <> '';
CREATE TABLE IF NOT EXISTS v88_restore_jobs (
 id text PRIMARY KEY, artifact_id text NOT NULL, safety_artifact_id text NOT NULL DEFAULT '', task_id text NOT NULL DEFAULT '',
 plan_id text NOT NULL, target_path text NOT NULL, target_database text NOT NULL DEFAULT '', state text NOT NULL,
 progress integer NOT NULL DEFAULT 0, cancellable boolean NOT NULL DEFAULT false, error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL, reliability_json jsonb NOT NULL DEFAULT '{}'::jsonb
);
CREATE TABLE IF NOT EXISTS app_templates (
 id text PRIMARY KEY, slug text NOT NULL UNIQUE, name text NOT NULL, description text NOT NULL DEFAULT '',
 category text NOT NULL DEFAULT '', publisher text NOT NULL DEFAULT '', official boolean NOT NULL DEFAULT false,
 runtime_type text NOT NULL, metadata_json jsonb NOT NULL DEFAULT '{}'::jsonb,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS app_template_versions (
 template_id text NOT NULL REFERENCES app_templates(id) ON DELETE CASCADE, version text NOT NULL,
 release_notes text NOT NULL DEFAULT '', deployment_id text NOT NULL, created_at timestamptz NOT NULL,
 PRIMARY KEY(template_id, version)
);
CREATE TABLE IF NOT EXISTS app_instances (
 id text PRIMARY KEY, template_id text NOT NULL REFERENCES app_templates(id), template_version text NOT NULL,
 name text NOT NULL, host_id text NOT NULL REFERENCES hosts(id) ON DELETE CASCADE, deployment_task_id text,
 status text NOT NULL, runtime_type text NOT NULL, compose_project text NOT NULL DEFAULT '', compose_file text NOT NULL DEFAULT '',
 ports_json jsonb NOT NULL DEFAULT '[]'::jsonb, volumes_json jsonb NOT NULL DEFAULT '[]'::jsonb,
 health_status text NOT NULL DEFAULT 'unknown', health_reason text NOT NULL DEFAULT '', health_checked_at timestamptz,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS app_instance_configs (
 instance_id text NOT NULL REFERENCES app_instances(id) ON DELETE CASCADE, key text NOT NULL,
 value_json jsonb NOT NULL DEFAULT '""'::jsonb, is_secret boolean NOT NULL DEFAULT false,
 updated_at timestamptz NOT NULL, PRIMARY KEY(instance_id, key)
);
CREATE TABLE IF NOT EXISTS app_instance_secrets (
 instance_id text NOT NULL REFERENCES app_instances(id) ON DELETE CASCADE, key text NOT NULL,
 ciphertext text NOT NULL, updated_at timestamptz NOT NULL, PRIMARY KEY(instance_id, key)
);
CREATE TABLE IF NOT EXISTS app_deployments (
 id text PRIMARY KEY, instance_id text NOT NULL REFERENCES app_instances(id) ON DELETE CASCADE,
 task_id text NOT NULL DEFAULT '', operation text NOT NULL, from_version text NOT NULL DEFAULT '',
 to_version text NOT NULL DEFAULT '', status text NOT NULL, error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS app_operation_leases (
 instance_id text PRIMARY KEY REFERENCES app_instances(id) ON DELETE CASCADE, owner text NOT NULL,
 operation text NOT NULL, version bigint NOT NULL, lease_until timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
-- V1.1 single-host Virtual Machine Lab. The VM data itself is always outside
-- the release tree; these rows track ownership and committed capacity only.
CREATE TABLE IF NOT EXISTS vmlab_capacity (
 id text PRIMARY KEY CHECK(id='local'), cpu_total integer NOT NULL CHECK(cpu_total>=0),
 cpu_host_reserve integer NOT NULL CHECK(cpu_host_reserve>=0), cpu_committed integer NOT NULL DEFAULT 0 CHECK(cpu_committed>=0),
 memory_total_bytes bigint NOT NULL CHECK(memory_total_bytes>=0), memory_host_reserve_bytes bigint NOT NULL CHECK(memory_host_reserve_bytes>=0),
 memory_committed_bytes bigint NOT NULL DEFAULT 0 CHECK(memory_committed_bytes>=0),
 disk_total_bytes bigint NOT NULL CHECK(disk_total_bytes>=0), disk_host_reserve_bytes bigint NOT NULL CHECK(disk_host_reserve_bytes>=0),
 disk_committed_bytes bigint NOT NULL DEFAULT 0 CHECK(disk_committed_bytes>=0),
 measured_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS vmlab_images (
 id text PRIMARY KEY, distribution text NOT NULL, version text NOT NULL, architecture text NOT NULL,
 format text NOT NULL CHECK(format='qcow2'), source_url text NOT NULL, sha256 text NOT NULL,
 minimum_disk_bytes bigint NOT NULL CHECK(minimum_disk_bytes>0), seed_format text NOT NULL,
 state text NOT NULL CHECK(state IN ('catalogue','downloading','verified','failed')),
 bytes_downloaded bigint NOT NULL DEFAULT 0 CHECK(bytes_downloaded>=0), bytes_total bigint,
 cached_path text NOT NULL DEFAULT '', verified_at timestamptz, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS vmlab_networks (
 id text PRIMARY KEY, cidr text NOT NULL UNIQUE, gateway text NOT NULL, pool_start text NOT NULL, pool_end text NOT NULL,
 state text NOT NULL CHECK(state IN ('planned','ready','degraded','disabled')),
 domain_name text NOT NULL UNIQUE, last_checked_at timestamptz, check_reason text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS vmlab_instances (
 id text PRIMARY KEY, user_id text NOT NULL REFERENCES users(id), host_id text,
 task_id text NOT NULL UNIQUE REFERENCES tasks(id), name text NOT NULL, image_id text NOT NULL REFERENCES vmlab_images(id),
 vcpu integer NOT NULL CHECK(vcpu>0), memory_bytes bigint NOT NULL CHECK(memory_bytes>0), disk_bytes bigint NOT NULL CHECK(disk_bytes>0),
 network_id text NOT NULL REFERENCES vmlab_networks(id), ipv4 text, credential_id text NOT NULL REFERENCES credentials(id),
 username text NOT NULL, ssh_host_key text NOT NULL DEFAULT '', ssh_host_key_private_enc text NOT NULL DEFAULT '', state text NOT NULL CHECK(state IN ('reserved','provisioning','running','ready','stopped','failed','deleting','orphaned')),
 reason text NOT NULL DEFAULT '', idempotency_key text NOT NULL, config_hash text NOT NULL, config_json jsonb NOT NULL,
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
 UNIQUE(user_id,idempotency_key)
);
-- A permanently purged VM remains as an audit/idempotency tombstone. Allow
-- its human-readable name to be reused while preserving uniqueness for every
-- live or retained instance. Drop the pre-v23 global constraint on upgrade.
ALTER TABLE vmlab_instances DROP CONSTRAINT IF EXISTS vmlab_instances_name_key;
CREATE UNIQUE INDEX IF NOT EXISTS vmlab_instances_active_name_unique
 ON vmlab_instances(name) WHERE state <> 'deleted';
ALTER TABLE vmlab_instances ADD COLUMN IF NOT EXISTS ssh_host_key text NOT NULL DEFAULT '';
ALTER TABLE vmlab_instances ADD COLUMN IF NOT EXISTS ssh_host_key_private_enc text NOT NULL DEFAULT '';
DO $$
DECLARE state_check text;
BEGIN
 SELECT pg_get_constraintdef(oid) INTO state_check FROM pg_constraint
  WHERE conrelid='vmlab_instances'::regclass AND conname='vmlab_instances_state_check';
 IF state_check IS NULL OR position('retained' in state_check)=0 OR position('deleted' in state_check)=0 THEN
  ALTER TABLE vmlab_instances DROP CONSTRAINT IF EXISTS vmlab_instances_state_check;
  ALTER TABLE vmlab_instances ADD CONSTRAINT vmlab_instances_state_check
   CHECK(state IN ('reserved','provisioning','running','ready','stopped','failed','deleting','orphaned','retained','deleted'));
 END IF;
END $$;
-- A person's group and note for a VM, apart from the lifecycle rows.
CREATE TABLE IF NOT EXISTS vmlab_instance_labels (
 instance_id text PRIMARY KEY,
 group_name text NOT NULL DEFAULT '',
 note text NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS vmlab_ip_leases (
 network_id text NOT NULL REFERENCES vmlab_networks(id), address text NOT NULL,
 instance_id text NOT NULL UNIQUE REFERENCES vmlab_instances(id), state text NOT NULL CHECK(state IN ('reserved','active','orphaned')),
 created_at timestamptz NOT NULL, PRIMARY KEY(network_id,address)
);
CREATE TABLE IF NOT EXISTS vmlab_disks (
 id text PRIMARY KEY, instance_id text NOT NULL REFERENCES vmlab_instances(id), kind text NOT NULL CHECK(kind IN ('system','data')),
 label text NOT NULL, format text NOT NULL CHECK(format='qcow2'), logical_bytes bigint NOT NULL CHECK(logical_bytes>0),
 path_key text NOT NULL UNIQUE, backing_image_id text REFERENCES vmlab_images(id), state text NOT NULL,
 retained boolean NOT NULL DEFAULT false, created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL,
 UNIQUE(instance_id,label)
);
CREATE TABLE IF NOT EXISTS vmlab_operations (
 id text PRIMARY KEY, instance_id text NOT NULL REFERENCES vmlab_instances(id), task_id text NOT NULL UNIQUE REFERENCES tasks(id),
 operation text NOT NULL CHECK(operation IN ('create','start','stop','restart','delete','retain-delete')),
 idempotency_key text NOT NULL UNIQUE, phase text NOT NULL, checkpoint text NOT NULL DEFAULT '',
 state text NOT NULL, payload_json jsonb NOT NULL DEFAULT '{}'::jsonb, reason text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL, updated_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS vmlab_instances_user_updated ON vmlab_instances(user_id,updated_at DESC);
ALTER TABLE vmlab_operations DROP CONSTRAINT IF EXISTS vmlab_operations_operation_check;
ALTER TABLE vmlab_operations ADD CONSTRAINT vmlab_operations_operation_check
 CHECK (operation IN ('create','start','stop','restart','delete','retain-delete'));
CREATE INDEX IF NOT EXISTS vmlab_operations_recovery ON vmlab_operations(state,updated_at);
-- AI memory/context additions are forward-compatible with existing V1.1 data.
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS scope_id text NOT NULL DEFAULT '';
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS memory_type text NOT NULL DEFAULT 'fact';
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS source_type text NOT NULL DEFAULT 'user_explicit';
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS source_id text NOT NULL DEFAULT '';
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS importance numeric NOT NULL DEFAULT 0.5;
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS evidence_class text NOT NULL DEFAULT 'observed';
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS last_used_at timestamptz;
ALTER TABLE ai_memory_entries ADD COLUMN IF NOT EXISTS deleted_at timestamptz;
CREATE INDEX IF NOT EXISTS ai_memory_user_scope_updated ON ai_memory_entries(user_id, scope, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_scope_target_updated ON ai_memory_entries(user_id, scope, host_id, project_id, task_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS ai_memory_expiry ON ai_memory_entries(user_id, expires_at, deleted_at);
ALTER TABLE ai_memory_entries DROP CONSTRAINT IF EXISTS ai_memory_entries_user_id_scope_host_id_project_id_task_id_memory_key_key;
DROP INDEX IF EXISTS ai_memory_scope_key;
CREATE UNIQUE INDEX IF NOT EXISTS ai_memory_scope_key ON ai_memory_entries(user_id, scope, scope_id, host_id, project_id, task_id, memory_key);
CREATE TABLE IF NOT EXISTS ai_conversation_summaries (
 id text PRIMARY KEY,
 user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 conversation_id text NOT NULL REFERENCES ai_conversations(id) ON DELETE CASCADE,
 summary text NOT NULL,
 version integer NOT NULL DEFAULT 1,
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 UNIQUE(user_id, conversation_id)
);
CREATE INDEX IF NOT EXISTS ai_summary_user_updated ON ai_conversation_summaries(user_id, updated_at DESC);
-- One-time repair for compute commitments leaked by older orphaned-create
-- deletion flows. The marker and ledger decrement share this schema transaction.
DO $$
DECLARE
  candidate_count bigint;
  committed_cpu bigint;
  committed_memory bigint;
  updated_rows integer;
BEGIN
  SELECT COUNT(*), COALESCE(SUM(i.vcpu), 0), COALESCE(SUM(i.memory_bytes), 0)
    INTO candidate_count, committed_cpu, committed_memory
    FROM vmlab_operations o
    JOIN vmlab_instances i ON i.id=o.instance_id
   WHERE o.operation IN ('delete','retain-delete')
     AND o.state='settled'
     AND ((o.checkpoint='purged' AND i.state='deleted') OR (o.checkpoint='retained' AND i.state='retained'))
     AND o.payload_json->>'previousState'='orphaned'
     AND COALESCE(o.payload_json->>'computeReleased','false') <> 'true';
  IF candidate_count > 0 THEN
    UPDATE vmlab_capacity
       SET cpu_committed=cpu_committed-committed_cpu::integer,
           memory_committed_bytes=memory_committed_bytes-committed_memory,
           updated_at=now()
     WHERE id='local'
       AND cpu_committed >= committed_cpu
       AND memory_committed_bytes >= committed_memory;
    GET DIAGNOSTICS updated_rows = ROW_COUNT;
    IF updated_rows <> 1 THEN
      RAISE EXCEPTION 'VMLab orphan delete compute commitment repair could not reconcile the capacity ledger';
    END IF;
    UPDATE vmlab_operations o
       SET payload_json=o.payload_json || jsonb_build_object('computeReleased', true), updated_at=now()
      FROM vmlab_instances i
     WHERE i.id=o.instance_id
       AND o.operation IN ('delete','retain-delete')
       AND o.state='settled'
       AND ((o.checkpoint='purged' AND i.state='deleted') OR (o.checkpoint='retained' AND i.state='retained'))
       AND o.payload_json->>'previousState'='orphaned'
       AND COALESCE(o.payload_json->>'computeReleased','false') <> 'true';
  END IF;
END $$;
-- Account features (profile, forced password change, lockout, TOTP, session
-- metadata, host-group grants). Additive and idempotent within schema 27.
ALTER TABLE users ADD COLUMN IF NOT EXISTS display_name text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS email text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS note text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS must_change_password boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_changed_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS failed_login_count integer NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN IF NOT EXISTS locked_until timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_secret text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS totp_enabled boolean NOT NULL DEFAULT false;
ALTER TABLE users ADD COLUMN IF NOT EXISTS expires_at timestamptz;
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS client_ip text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS user_agent text NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS last_seen_at timestamptz;
CREATE INDEX IF NOT EXISTS sessions_user_id ON sessions(user_id);
CREATE TABLE IF NOT EXISTS user_host_group_permissions (
 user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE,
 group_id text NOT NULL REFERENCES host_groups(id) ON DELETE CASCADE,
 created_at timestamptz NOT NULL,
 PRIMARY KEY(user_id, group_id)
);
-- Grant levels (view/operate/manage) and expiry (internal/hosts/levels.go).
ALTER TABLE user_host_permissions ADD COLUMN IF NOT EXISTS level text NOT NULL DEFAULT 'operate';
ALTER TABLE user_host_permissions ADD COLUMN IF NOT EXISTS expires_at timestamptz;
ALTER TABLE user_host_group_permissions ADD COLUMN IF NOT EXISTS level text NOT NULL DEFAULT 'operate';
ALTER TABLE user_host_group_permissions ADD COLUMN IF NOT EXISTS expires_at timestamptz;
-- Offsite backup copies (internal/backupcenter/offsite.go): S3-compatible
-- buckets or SFTP folders, and each copy made to them. Additive within 27.
CREATE TABLE IF NOT EXISTS v88_backup_offsite_targets (
 id text PRIMARY KEY,
 name text NOT NULL,
 kind text NOT NULL,
 config text NOT NULL DEFAULT '{}',
 secret text NOT NULL DEFAULT '',
 enabled boolean NOT NULL DEFAULT true,
 last_check_at timestamptz,
 last_error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL
);
CREATE TABLE IF NOT EXISTS v88_backup_offsite_copies (
 id text PRIMARY KEY,
 target_id text NOT NULL REFERENCES v88_backup_offsite_targets(id) ON DELETE CASCADE,
 kind text NOT NULL,
 ref text NOT NULL,
 name text NOT NULL DEFAULT '',
 remote_key text NOT NULL DEFAULT '',
 size bigint NOT NULL DEFAULT 0,
 encrypted boolean NOT NULL DEFAULT false,
 state text NOT NULL,
 attempts integer NOT NULL DEFAULT 0,
 error text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 uploaded_at timestamptz,
 next_attempt_at timestamptz,
 UNIQUE(target_id, kind, ref)
);
-- Alert hub (internal/alerthub): every alert from every source, and the
-- silences / maintenance windows applied to them. Additive within 27.
CREATE TABLE IF NOT EXISTS alert_hub_events (
 id text PRIMARY KEY,
 source text NOT NULL,
 key text NOT NULL,
 level text NOT NULL,
 title text NOT NULL DEFAULT '',
 text text NOT NULL DEFAULT '',
 host_id text NOT NULL DEFAULT '',
 state text NOT NULL,
 count integer NOT NULL DEFAULT 1,
 first_at timestamptz NOT NULL,
 last_at timestamptz NOT NULL,
 resolved_at timestamptz,
 notified_at timestamptz,
 silenced text NOT NULL DEFAULT '',
 suppressed text NOT NULL DEFAULT '',
 ack_by text NOT NULL DEFAULT '',
 ack_at timestamptz
);
ALTER TABLE alert_hub_events ADD COLUMN IF NOT EXISTS incident_id text NOT NULL DEFAULT '';
ALTER TABLE alert_hub_events ADD COLUMN IF NOT EXISTS remediation text NOT NULL DEFAULT '';
ALTER TABLE alert_hub_events ADD COLUMN IF NOT EXISTS escalated text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS alert_hub_events_active ON alert_hub_events(source, key) WHERE state <> 'resolved';
CREATE INDEX IF NOT EXISTS alert_hub_events_incident ON alert_hub_events(incident_id) WHERE incident_id <> '';
CREATE INDEX IF NOT EXISTS alert_hub_events_last ON alert_hub_events(last_at DESC);
CREATE INDEX IF NOT EXISTS alert_hub_events_host_last ON alert_hub_events(host_id, last_at DESC) WHERE host_id <> '';
CREATE INDEX IF NOT EXISTS alert_hub_events_state_last ON alert_hub_events(state, last_at DESC);
CREATE INDEX IF NOT EXISTS alert_instances_state_fired ON alert_instances(state, fired_at DESC);
CREATE INDEX IF NOT EXISTS alert_instances_host_state ON alert_instances(host_id, state);
CREATE INDEX IF NOT EXISTS alert_events_instance_occurred ON alert_events(alert_instance_id, occurred_at DESC);
CREATE TABLE IF NOT EXISTS alert_hub_silences (
 id text PRIMARY KEY,
 name text NOT NULL,
 spec text NOT NULL DEFAULT '{}',
 starts_at timestamptz,
 ends_at timestamptz,
 enabled boolean NOT NULL DEFAULT true,
 created_by text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL
);
ALTER TABLE ai_messages ADD COLUMN IF NOT EXISTS images_json text NOT NULL DEFAULT '[]';
-- Audit hash chain (delivery plan 1.9): each record's place, the previous
-- record's hash and its own; audit_chain holds the head and the retention
-- anchor.
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS chain_seq bigint;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS prev_hash text;
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS row_hash text;
CREATE UNIQUE INDEX IF NOT EXISTS audit_events_chain_seq ON audit_events(chain_seq) WHERE chain_seq IS NOT NULL;
CREATE TABLE IF NOT EXISTS audit_chain (id integer PRIMARY KEY CHECK (id = 1), seq bigint NOT NULL, hash text NOT NULL, pruned_seq bigint NOT NULL DEFAULT 0, pruned_hash text NOT NULL DEFAULT '');
INSERT INTO audit_chain (id, seq, hash, pruned_seq, pruned_hash) VALUES (1, 0, '', 0, '') ON CONFLICT (id) DO NOTHING;
-- Email verification and mail language (account plan A2,
-- internal/auth/email.go). A new address waits in email_pending until its
-- link (token stored as a hash) is opened. Additive within 28.
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_verified_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_pending text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_token_hash text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS email_token_expires_at timestamptz;
ALTER TABLE users ADD COLUMN IF NOT EXISTS mail_language text NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS users_email_token ON users(email_token_hash) WHERE email_token_hash <> '';
-- Two-factor recovery codes (account plan A6, internal/auth/recovery.go):
-- one row per unused code, stored as a hash and deleted when used.
CREATE TABLE IF NOT EXISTS user_recovery_codes (user_id text NOT NULL REFERENCES users(id) ON DELETE CASCADE, code_hash text NOT NULL, created_at timestamptz NOT NULL, PRIMARY KEY (user_id, code_hash));
-- Password reset links (account plan A4, internal/auth/reset.go): one live
-- link per account, stored as a hash, 15 minutes.
ALTER TABLE users ADD COLUMN IF NOT EXISTS reset_token_hash text NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS reset_token_expires_at timestamptz;
CREATE INDEX IF NOT EXISTS users_reset_token ON users(reset_token_hash) WHERE reset_token_hash <> '';
-- Invitations (account plan A3, internal/auth/invite.go): the token is
-- stored as a hash; claimed_at holds a link while its account is being made.
CREATE TABLE IF NOT EXISTS user_invites (id text PRIMARY KEY, token_hash text NOT NULL UNIQUE, email text NOT NULL, role text NOT NULL, level text NOT NULL DEFAULT '', host_ids text NOT NULL DEFAULT '[]', created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL, expires_at timestamptz NOT NULL, claimed_at timestamptz, used_at timestamptz, used_by text, revoked_at timestamptz);
-- Devices (browser type + network) each account signed in from, kept 90 days for new-sign-in notices.
CREATE TABLE IF NOT EXISTS user_known_devices (user_id text NOT NULL, device_key text NOT NULL, first_seen timestamptz NOT NULL, last_seen timestamptz NOT NULL, PRIMARY KEY (user_id, device_key));
-- Passkeys (account plan A7): one row per credential, the WebAuthn credential record as JSON; each account's random user handle.
CREATE TABLE IF NOT EXISTS user_passkeys (id text PRIMARY KEY, user_id text NOT NULL, name text NOT NULL, credential text NOT NULL, created_at timestamptz NOT NULL, last_used_at timestamptz);
CREATE INDEX IF NOT EXISTS user_passkeys_user ON user_passkeys(user_id);
CREATE TABLE IF NOT EXISTS user_passkey_handles (user_id text PRIMARY KEY, handle text NOT NULL UNIQUE);
-- Single sign-on (internal/auth/external.go): the OIDC subject or directory login linked to an account.
CREATE TABLE IF NOT EXISTS user_identities (provider text NOT NULL, subject text NOT NULL, user_id text NOT NULL, created_at timestamptz NOT NULL, last_login_at timestamptz, PRIMARY KEY (provider, subject));
CREATE INDEX IF NOT EXISTS user_identities_user ON user_identities(user_id);
-- Trust ladder (design T, internal/remedy/track.go): one row per fix and
-- per change of a category's mode. Times are fixed-width UTC text, as the
-- store also creates these tables on SQLite.
CREATE TABLE IF NOT EXISTS remedy_runs (id text PRIMARY KEY, event_id text NOT NULL, runbook_id text NOT NULL, category text NOT NULL DEFAULT '', host_id text NOT NULL DEFAULT '', mode text NOT NULL, outcome text NOT NULL, run_by text NOT NULL DEFAULT '', started_at text NOT NULL, finished_at text NOT NULL DEFAULT '', note text NOT NULL DEFAULT '', followed_by text NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS remedy_runs_started ON remedy_runs(started_at);
CREATE INDEX IF NOT EXISTS remedy_runs_host ON remedy_runs(host_id, runbook_id, started_at);
CREATE TABLE IF NOT EXISTS remedy_ladder_log (id text PRIMARY KEY, category text NOT NULL, from_mode text NOT NULL, to_mode text NOT NULL, reason text NOT NULL DEFAULT '', changed_by text NOT NULL DEFAULT '', hosts text NOT NULL DEFAULT '[]', changed_at text NOT NULL);
CREATE INDEX IF NOT EXISTS remedy_ladder_log_category ON remedy_ladder_log(category, changed_at);
CREATE TABLE IF NOT EXISTS duty_item_state (item_key TEXT PRIMARY KEY, dismissed INTEGER NOT NULL DEFAULT 0, snoozed_until TEXT NOT NULL DEFAULT '', reason TEXT NOT NULL DEFAULT '', changed_by TEXT NOT NULL DEFAULT '', changed_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS duty_seen (item_key TEXT PRIMARY KEY, first_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS duty_seen_first ON duty_seen(first_at);

-- Change tracking (design C): rules that stop asking about outside changes.
CREATE TABLE IF NOT EXISTS change_ignore_rules (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, category TEXT NOT NULL, pattern TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS change_ignore_rules_host ON change_ignore_rules(host_id);

-- Blueprint runs (design B): the run is a JSON document.
CREATE TABLE IF NOT EXISTS blueprint_runs (id TEXT PRIMARY KEY, blueprint TEXT NOT NULL, host_id TEXT NOT NULL, user_id TEXT NOT NULL, status TEXT NOT NULL, pending INTEGER NOT NULL DEFAULT 0, data TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS blueprint_runs_host ON blueprint_runs(host_id, created_at);
CREATE INDEX IF NOT EXISTS blueprint_runs_status ON blueprint_runs(status);
CREATE TABLE IF NOT EXISTS backup_drills (id TEXT PRIMARY KEY, policy_id TEXT NOT NULL, mode TEXT NOT NULL, status TEXT NOT NULL, at TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS backup_drills_policy ON backup_drills(policy_id, at);
CREATE INDEX IF NOT EXISTS backup_drills_status ON backup_drills(status);
-- Off-site panel restore drills (internal/backupcenter/panel_drill.go): one
-- row per drill of an off-site panel bundle copy, the report as JSON, and a
-- per-target claim so two panel processes never drill the same target at
-- once. Times are fixed-width UTC text; the store also creates these tables.
CREATE TABLE IF NOT EXISTS panel_offsite_drills (id TEXT PRIMARY KEY, target_id TEXT NOT NULL, status TEXT NOT NULL, at TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS panel_offsite_drills_target ON panel_offsite_drills(target_id, at);
CREATE TABLE IF NOT EXISTS panel_offsite_drill_claims (target_id TEXT PRIMARY KEY, owner TEXT NOT NULL, expires_at TEXT NOT NULL);

INSERT INTO schema_version(version, applied_at) VALUES (28, now())
ON CONFLICT(version) DO UPDATE SET applied_at = EXCLUDED.applied_at;
COMMIT;

-- Trials (design F2): a change on probation, judged against itself before the change.
CREATE TABLE IF NOT EXISTS trials (id TEXT PRIMARY KEY, kind TEXT NOT NULL, host_id TEXT NOT NULL DEFAULT '', cluster_id TEXT NOT NULL DEFAULT '', object TEXT NOT NULL, actor_kind TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, ends_at TEXT NOT NULL, state TEXT NOT NULL, restore_ref TEXT NOT NULL DEFAULT '', baseline_from TEXT NOT NULL DEFAULT '', verdict_reason TEXT NOT NULL DEFAULT '', reason_en TEXT NOT NULL DEFAULT '', task_id TEXT NOT NULL DEFAULT '', spec TEXT NOT NULL DEFAULT '{}', decided_at TEXT NOT NULL DEFAULT '', decided_by TEXT NOT NULL DEFAULT '', label TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS trials_host ON trials(host_id);
CREATE INDEX IF NOT EXISTS trials_state ON trials(state);

-- K8s code to image (design KA2): builds, their logs, build sources (sealed webhook secret and token inside data) and per-cluster limits. Times are fixed-width UTC text; the k8s store also creates these tables on SQLite.
CREATE TABLE IF NOT EXISTS k8s_builds (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, repo TEXT NOT NULL, ref TEXT NOT NULL, commit_sha TEXT NOT NULL DEFAULT '', image TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, started_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '', log_key TEXT NOT NULL DEFAULT '', source_id TEXT NOT NULL DEFAULT '', data TEXT NOT NULL DEFAULT '{}');
CREATE INDEX IF NOT EXISTS k8s_builds_cluster ON k8s_builds(cluster_id, started_at);
CREATE TABLE IF NOT EXISTS k8s_build_logs (log_key TEXT PRIMARY KEY, log TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS k8s_build_sources (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, data TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS k8s_build_config (cluster_id TEXT PRIMARY KEY, data TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS k8s_releases (id TEXT PRIMARY KEY, cluster_id TEXT NOT NULL, state TEXT NOT NULL, started_at TEXT NOT NULL, data TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS k8s_releases_cluster ON k8s_releases(cluster_id, started_at);
-- log audit (LA1): host events in per-host hash chains; internal/logaudit
CREATE TABLE IF NOT EXISTS log_audit_events (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, source TEXT NOT NULL, seq BIGINT NOT NULL DEFAULT 0, chain_seq BIGINT NOT NULL, kind TEXT NOT NULL, severity TEXT NOT NULL, actor TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', fields TEXT NOT NULL DEFAULT '{}', trace_id TEXT NOT NULL DEFAULT '', at TEXT NOT NULL, received_at TEXT NOT NULL, clock_suspect INTEGER NOT NULL DEFAULT 0, prev_hash TEXT NOT NULL, hash TEXT NOT NULL);
CREATE UNIQUE INDEX IF NOT EXISTS log_audit_events_chain ON log_audit_events(host_id, chain_seq);
CREATE INDEX IF NOT EXISTS log_audit_events_host_at ON log_audit_events(host_id, at);
CREATE INDEX IF NOT EXISTS log_audit_events_kind_at ON log_audit_events(kind, at);
CREATE INDEX IF NOT EXISTS log_audit_events_received ON log_audit_events(received_at);
CREATE TABLE IF NOT EXISTS log_audit_sources (host_id TEXT NOT NULL, source TEXT NOT NULL, epoch TEXT NOT NULL DEFAULT '', last_seq BIGINT NOT NULL DEFAULT 0, last_at TEXT NOT NULL DEFAULT '', received_at TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT '', buffer_bytes BIGINT NOT NULL DEFAULT 0, dropped BIGINT NOT NULL DEFAULT 0, gaps BIGINT NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (host_id, source));
CREATE TABLE IF NOT EXISTS log_audit_anchors (host_id TEXT PRIMARY KEY, chain_seq BIGINT NOT NULL, hash TEXT NOT NULL, moved_at TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS log_audit_checks (host_id TEXT PRIMARY KEY, checked_at TEXT NOT NULL, result TEXT NOT NULL);
-- Why a transfer stopped (B4-04, 2026-11 inspection).
ALTER TABLE transfer_tasks ADD COLUMN IF NOT EXISTS last_error TEXT NOT NULL DEFAULT '';
-- Task center secondary indexes for list, summary, retry lookup, and log pagination.
CREATE INDEX IF NOT EXISTS tasks_created_at_idx ON tasks(created_at DESC);
CREATE INDEX IF NOT EXISTS tasks_status_updated_idx ON tasks(status, updated_at DESC);
CREATE INDEX IF NOT EXISTS tasks_retry_of_idx ON tasks(retry_of);
CREATE INDEX IF NOT EXISTS tasks_host_created_idx ON tasks(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS tasks_source_created_idx ON tasks(source, created_at DESC);
CREATE INDEX IF NOT EXISTS task_logs_task_seq_idx ON task_logs(task_id, sequence);
-- Task priority, delayed execution, DAG dependency, and per-task timeout.
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS priority integer NOT NULL DEFAULT 0;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS run_after timestamptz;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS depends_on text NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS timeout_seconds integer NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS tasks_schedule_idx ON tasks(status, priority DESC, run_after, created_at ASC);
CREATE INDEX IF NOT EXISTS tasks_depends_on_idx ON tasks(depends_on);
-- User module indexes for expired session cleanup, temporary user expiry, and login history.
CREATE INDEX IF NOT EXISTS sessions_expires_at_idx ON sessions(expires_at);
CREATE INDEX IF NOT EXISTS users_expires_at_idx ON users(expires_at) WHERE expires_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS audit_events_user_created_idx ON audit_events(user_id, created_at DESC);
-- Hot-table secondary indexes for scale and retention pruning (Track 4).
CREATE INDEX IF NOT EXISTS monitoring_samples_captured_at_idx ON monitoring_samples(captured_at);
CREATE INDEX IF NOT EXISTS audit_events_created_at_idx ON audit_events(created_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_host_created_idx ON audit_events(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS audit_events_action_created_idx ON audit_events(action, created_at DESC);
CREATE INDEX IF NOT EXISTS host_group_bindings_group_idx ON host_group_bindings(group_id);
CREATE INDEX IF NOT EXISTS host_tag_bindings_tag_idx ON host_tag_bindings(tag_id);
CREATE INDEX IF NOT EXISTS user_host_permissions_host_idx ON user_host_permissions(host_id);
CREATE INDEX IF NOT EXISTS user_host_group_permissions_group_idx ON user_host_group_permissions(group_id);
CREATE INDEX IF NOT EXISTS transfer_tasks_user_updated_idx ON transfer_tasks(user_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS v88_backup_artifacts_host_created_idx ON v88_backup_artifacts(host_id, created_at DESC);
CREATE INDEX IF NOT EXISTS v88_backup_jobs_policy_created_idx ON v88_backup_jobs(policy_id, created_at DESC);
CREATE INDEX IF NOT EXISTS v88_restore_jobs_created_idx ON v88_restore_jobs(created_at DESC);
CREATE INDEX IF NOT EXISTS v88_backup_offsite_copies_state_idx ON v88_backup_offsite_copies(state, next_attempt_at);
CREATE INDEX IF NOT EXISTS alert_rules_host_idx ON alert_rules(host_id);
CREATE INDEX IF NOT EXISTS notifications_user_created_idx ON notifications(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS ai_messages_conv_created_idx ON ai_messages(conversation_id, created_at);
CREATE INDEX IF NOT EXISTS ai_conversations_user_updated_idx ON ai_conversations(user_id, updated_at DESC);
