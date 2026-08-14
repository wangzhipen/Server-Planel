'use strict';

/** Application-lifecycle SQLite connection, schema migrations, and V1.2 asset import. */
const fs = require('fs');
const path = require('path');
const sqlite3 = require('sqlite3');

let applicationDatabase = null;

function now() { return new Date().toISOString(); }
function resolvePaths(options = {}) {
  const dataDir = path.resolve(options.dataDir || process.env.PANEL_DATA_DIR || path.join(__dirname, '..', 'data'));
  const dbPath = path.resolve(options.dbPath || process.env.PANEL_DB_PATH || path.join(dataDir, 'panel.db'));
  const legacyAssetPath = path.resolve(options.legacyAssetPath || path.join(dataDir, 'host-assets.json'));
  if (path.extname(dbPath).toLowerCase() !== '.db') throw new Error('PANEL_DB_PATH must point to a .db file');
  const relativeDbPath = path.relative(dataDir, dbPath);
  if (relativeDbPath.startsWith('..') || path.isAbsolute(relativeDbPath)) throw new Error('PANEL_DB_PATH must remain inside PANEL_DATA_DIR');
  return { dataDir, dbPath, legacyAssetPath };
}

function databaseError(error, operation) {
  const wrapped = new Error('Database persistence is unavailable');
  wrapped.code = 'DATABASE_UNAVAILABLE';
  wrapped.cause = error;
  wrapped.operation = operation;
  return wrapped;
}

function wrapDatabase(native, paths) {
  let operationQueue = Promise.resolve();
  const call = (method, sql, params = []) => new Promise((resolve, reject) => {
    native[method](sql, params, function callback(error, value) {
      if (error) return reject(databaseError(error, method));
      return resolve(method === 'run' ? { lastID: this.lastID, changes: this.changes } : value);
    });
  });
  const exec = sql => new Promise((resolve, reject) => native.exec(sql, error => error ? reject(databaseError(error, 'exec')) : resolve()));
  const enqueue = work => {
    const action = operationQueue.then(work);
    operationQueue = action.catch(() => {});
    return action;
  };
  const direct = {
    run: (sql, params) => call('run', sql, params),
    get: (sql, params) => call('get', sql, params),
    all: (sql, params) => call('all', sql, params),
    exec,
  };
  const api = {
    paths,
    run(sql, params) { return enqueue(() => direct.run(sql, params)); },
    get(sql, params) { return enqueue(() => direct.get(sql, params)); },
    all(sql, params) { return enqueue(() => direct.all(sql, params)); },
    exec(sql) { return enqueue(() => direct.exec(sql)); },
    async transaction(work) {
      return enqueue(async () => {
        await direct.exec('BEGIN IMMEDIATE');
        try { const result = await work(direct); await direct.exec('COMMIT'); return result; }
        catch (error) { try { await direct.exec('ROLLBACK'); } catch (rollbackError) { console.error('[DATABASE_ROLLBACK_FAILED]', JSON.stringify({ code: rollbackError.code, operation: rollbackError.operation })); } throw error; }
      });
    },
    close() { return enqueue(() => new Promise((resolve, reject) => native.close(error => error ? reject(databaseError(error, 'close')) : resolve()))); },
  };
  return api;
}

function openDatabase(paths) {
  return new Promise((resolve, reject) => {
    const native = new sqlite3.Database(paths.dbPath, sqlite3.OPEN_READWRITE | sqlite3.OPEN_CREATE, error => {
      if (error) return reject(databaseError(error, 'open'));
      return resolve(wrapDatabase(native, paths));
    });
  });
}

async function applySchema(database) {
  await database.exec('PRAGMA foreign_keys = ON; PRAGMA journal_mode = WAL; PRAGMA busy_timeout = 5000;');
  await database.exec(`
    CREATE TABLE IF NOT EXISTS schema_migrations (
      version INTEGER PRIMARY KEY,
      name TEXT NOT NULL,
      applied_at TEXT NOT NULL
    );
    CREATE TABLE IF NOT EXISTS data_migrations (
      name TEXT PRIMARY KEY,
      applied_at TEXT NOT NULL
    );
  `);
  const coreApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [1]);
  if (!coreApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE credentials (
        id TEXT PRIMARY KEY,
        name TEXT NOT NULL,
        type TEXT NOT NULL,
        username TEXT NOT NULL,
        encrypted_password TEXT,
        encrypted_private_key TEXT,
        encryption_version INTEGER NOT NULL,
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      CREATE TABLE hosts (
        id TEXT PRIMARY KEY,
        name TEXT NOT NULL,
        address TEXT NOT NULL,
        ssh_port INTEGER NOT NULL,
        rdp_port INTEGER NOT NULL,
        os TEXT NOT NULL,
        environment TEXT NOT NULL,
        monitor_type TEXT NOT NULL,
        credential_id TEXT NOT NULL,
        enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        migration_source_id TEXT,
        FOREIGN KEY (credential_id) REFERENCES credentials(id) ON DELETE RESTRICT
      );
      CREATE TABLE settings (
        key TEXT PRIMARY KEY,
        value TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      CREATE TABLE migration_mappings (
        source_type TEXT NOT NULL,
        source_id TEXT NOT NULL,
        target_type TEXT NOT NULL,
        target_id TEXT NOT NULL,
        created_at TEXT NOT NULL,
        PRIMARY KEY (source_type, source_id)
      );
      CREATE INDEX idx_hosts_name ON hosts(name);
      CREATE INDEX idx_hosts_address ON hosts(address);
      CREATE INDEX idx_hosts_credential_id ON hosts(credential_id);
      CREATE INDEX idx_credentials_name ON credentials(name);
      CREATE INDEX idx_migration_mappings_source ON migration_mappings(source_type, source_id);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [1, 'v1.3-core-schema', now()]);
  });
  const monitoringApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [2]);
  if (!monitoringApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE monitor_samples (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        host_id TEXT NOT NULL,
        collected_at TEXT NOT NULL,
        cpu_percent REAL,
        memory_used_bytes INTEGER,
        memory_total_bytes INTEGER,
        memory_percent REAL,
        load_1 REAL,
        load_5 REAL,
        load_15 REAL,
        network_rx_bytes_per_sec REAL,
        network_tx_bytes_per_sec REAL,
        process_count INTEGER,
        uptime_seconds INTEGER,
        collector_type TEXT NOT NULL,
        created_at TEXT NOT NULL,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE
      );
      CREATE TABLE monitor_disk_samples (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        host_id TEXT NOT NULL,
        collected_at TEXT NOT NULL,
        mount_point TEXT NOT NULL,
        filesystem TEXT,
        total_bytes INTEGER,
        used_bytes INTEGER,
        free_bytes INTEGER,
        usage_percent REAL,
        created_at TEXT NOT NULL,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE
      );
      CREATE TABLE monitor_events (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        host_id TEXT NOT NULL,
        event_type TEXT NOT NULL,
        severity TEXT NOT NULL,
        message TEXT NOT NULL,
        occurred_at TEXT NOT NULL,
        details TEXT,
        created_at TEXT NOT NULL,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE
      );
      CREATE INDEX idx_monitor_samples_host_collected ON monitor_samples(host_id, collected_at);
      CREATE INDEX idx_monitor_disk_samples_host_collected ON monitor_disk_samples(host_id, collected_at);
      CREATE INDEX idx_monitor_disk_samples_host_mount_collected ON monitor_disk_samples(host_id, mount_point, collected_at);
      CREATE INDEX idx_monitor_events_host_occurred ON monitor_events(host_id, occurred_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [2, 'v1.4-monitoring-schema', now()]);
  });
  const alertingApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [3]);
  if (!alertingApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE notification_channels (
        id TEXT PRIMARY KEY,
        name TEXT NOT NULL,
        type TEXT NOT NULL CHECK (type = 'webhook'),
        url TEXT NOT NULL,
        encrypted_secret TEXT,
        enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      CREATE TABLE alert_rules (
        id TEXT PRIMARY KEY,
        name TEXT NOT NULL,
        host_id TEXT NOT NULL,
        metric TEXT NOT NULL,
        operator TEXT NOT NULL,
        threshold REAL NOT NULL,
        severity TEXT NOT NULL CHECK (severity IN ('warning', 'critical')),
        duration_seconds INTEGER NOT NULL,
        recovery_duration_seconds INTEGER NOT NULL DEFAULT 0,
        cooldown_seconds INTEGER NOT NULL DEFAULT 0,
        channel_id TEXT,
        enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE,
        FOREIGN KEY (channel_id) REFERENCES notification_channels(id) ON DELETE SET NULL
      );
      CREATE TABLE alert_instances (
        id TEXT PRIMARY KEY,
        rule_id TEXT NOT NULL,
        host_id TEXT NOT NULL,
        mount_point TEXT NOT NULL DEFAULT '',
        state TEXT NOT NULL CHECK (state IN ('pending', 'firing', 'resolved')),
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
        current_value REAL,
        peak_value REAL,
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      CREATE TABLE alert_events (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        alert_instance_id TEXT NOT NULL,
        event_type TEXT NOT NULL CHECK (event_type IN ('pending', 'firing', 'resolved')),
        message TEXT NOT NULL,
        occurred_at TEXT NOT NULL,
        created_at TEXT NOT NULL,
        FOREIGN KEY (alert_instance_id) REFERENCES alert_instances(id) ON DELETE CASCADE
      );
      CREATE TABLE notification_deliveries (
        id TEXT PRIMARY KEY,
        channel_id TEXT,
        channel_name_snapshot TEXT NOT NULL,
        alert_instance_id TEXT,
        event_type TEXT NOT NULL,
        payload_json TEXT NOT NULL,
        status TEXT NOT NULL CHECK (status IN ('pending', 'sending', 'success', 'failed', 'dead')),
        attempt_count INTEGER NOT NULL DEFAULT 0,
        next_attempt_at TEXT,
        last_attempt_at TEXT,
        response_status INTEGER,
        error_code TEXT,
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      CREATE INDEX idx_alert_rules_host_enabled ON alert_rules(host_id, enabled);
      CREATE INDEX idx_alert_instances_state_host ON alert_instances(state, host_id);
      CREATE INDEX idx_alert_instances_rule_state ON alert_instances(rule_id, state);
      CREATE UNIQUE INDEX idx_alert_active_instance ON alert_instances(rule_id, host_id, mount_point) WHERE state IN ('pending', 'firing');
      CREATE INDEX idx_alert_events_instance_occurred ON alert_events(alert_instance_id, occurred_at);
      CREATE INDEX idx_notification_deliveries_status_next ON notification_deliveries(status, next_attempt_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [3, 'v1.4b-alerting-schema', now()]);
  });
  const softwareTasksApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [4]);
  if (!softwareTasksApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE software_tasks (
        id TEXT PRIMARY KEY,
        host_id TEXT,
        host_name_snapshot TEXT NOT NULL,
        host_address_snapshot TEXT NOT NULL,
        operation TEXT NOT NULL CHECK (operation IN ('install', 'uninstall')),
        software TEXT NOT NULL,
        version TEXT NOT NULL,
        status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'success', 'failed', 'cancelled')),
        phase TEXT NOT NULL,
        progress INTEGER NOT NULL DEFAULT 0 CHECK (progress >= 0 AND progress <= 100),
        created_by_user_id TEXT,
        created_by_username TEXT,
        created_at TEXT NOT NULL,
        queued_at TEXT NOT NULL,
        started_at TEXT,
        finished_at TEXT,
        exit_code INTEGER,
        error_code TEXT,
        error_message TEXT,
        cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK (cancel_requested IN (0, 1)),
        attempt INTEGER NOT NULL DEFAULT 0,
        options_json TEXT NOT NULL DEFAULT '{}',
        timeout_seconds INTEGER NOT NULL,
        worker_heartbeat_at TEXT
      );
      CREATE TABLE software_task_events (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        task_id TEXT NOT NULL,
        event_type TEXT NOT NULL,
        message TEXT NOT NULL,
        created_at TEXT NOT NULL,
        FOREIGN KEY (task_id) REFERENCES software_tasks(id) ON DELETE CASCADE
      );
      CREATE TABLE software_task_logs (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        task_id TEXT NOT NULL,
        sequence INTEGER NOT NULL,
        stream TEXT NOT NULL CHECK (stream IN ('stdout', 'stderr', 'system')),
        message TEXT NOT NULL,
        created_at TEXT NOT NULL,
        FOREIGN KEY (task_id) REFERENCES software_tasks(id) ON DELETE CASCADE,
        UNIQUE (task_id, sequence)
      );
      CREATE INDEX idx_software_tasks_status_created ON software_tasks(status, created_at);
      CREATE INDEX idx_software_tasks_host_status ON software_tasks(host_id, status);
      CREATE INDEX idx_software_tasks_created ON software_tasks(created_at);
      CREATE INDEX idx_software_task_logs_task_sequence ON software_task_logs(task_id, sequence);
      CREATE INDEX idx_software_task_events_task_created ON software_task_events(task_id, created_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [4, 'v1.5-software-task-schema', now()]);
  });
  const transferTasksApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [5]);
  if (!transferTasksApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE transfer_tasks (
        id TEXT PRIMARY KEY,
        type TEXT NOT NULL CHECK (type IN ('local_upload', 'sftp_upload', 'oss_upload')),
        direction TEXT NOT NULL CHECK (direction = 'upload'),
        host_id TEXT,
        source_type TEXT NOT NULL,
        source_name TEXT,
        source_path TEXT,
        destination_type TEXT NOT NULL,
        destination_path TEXT,
        file_name TEXT NOT NULL,
        total_bytes INTEGER NOT NULL CHECK (total_bytes >= 0),
        transferred_bytes INTEGER NOT NULL DEFAULT 0 CHECK (transferred_bytes >= 0),
        status TEXT NOT NULL CHECK (status IN ('pending', 'running', 'interrupted', 'success', 'failed', 'cancelled')),
        phase TEXT NOT NULL,
        progress_percent REAL NOT NULL DEFAULT 0,
        speed_bytes_per_sec REAL,
        eta_seconds INTEGER,
        checksum_algorithm TEXT,
        checksum_expected TEXT,
        checksum_actual TEXT,
        resume_supported INTEGER NOT NULL DEFAULT 0 CHECK (resume_supported IN (0, 1)),
        created_by_user_id TEXT,
        created_by_username TEXT,
        created_at TEXT NOT NULL,
        started_at TEXT,
        updated_at TEXT NOT NULL,
        finished_at TEXT,
        error_code TEXT,
        error_message TEXT,
        cancel_requested INTEGER NOT NULL DEFAULT 0 CHECK (cancel_requested IN (0, 1)),
        metadata_json TEXT NOT NULL DEFAULT '{}',
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE SET NULL
      );
      CREATE TABLE transfer_chunks (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        task_id TEXT NOT NULL,
        chunk_index INTEGER NOT NULL,
        offset_bytes INTEGER NOT NULL,
        size_bytes INTEGER NOT NULL,
        status TEXT NOT NULL CHECK (status IN ('pending', 'uploaded', 'verified', 'failed')),
        checksum TEXT,
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        FOREIGN KEY (task_id) REFERENCES transfer_tasks(id) ON DELETE CASCADE,
        UNIQUE (task_id, chunk_index)
      );
      CREATE TABLE transfer_events (
        id INTEGER PRIMARY KEY AUTOINCREMENT,
        task_id TEXT NOT NULL,
        event_type TEXT NOT NULL,
        message TEXT NOT NULL,
        created_at TEXT NOT NULL,
        FOREIGN KEY (task_id) REFERENCES transfer_tasks(id) ON DELETE CASCADE
      );
      CREATE INDEX idx_transfer_tasks_status_created ON transfer_tasks(status, created_at);
      CREATE INDEX idx_transfer_tasks_type_status ON transfer_tasks(type, status);
      CREATE INDEX idx_transfer_tasks_host_status ON transfer_tasks(host_id, status);
      CREATE INDEX idx_transfer_tasks_created ON transfer_tasks(created_at);
      CREATE INDEX idx_transfer_chunks_task_index ON transfer_chunks(task_id, chunk_index);
      CREATE INDEX idx_transfer_events_task_created ON transfer_events(task_id, created_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [5, 'v1.6-transfer-center-schema', now()]);
  });
  const aiApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [6]);
  if (!aiApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE ai_conversations (
        id TEXT PRIMARY KEY,
        title TEXT NOT NULL,
        created_by_user_id TEXT NOT NULL,
        created_by_username TEXT NOT NULL,
        default_host_id TEXT,
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        FOREIGN KEY (default_host_id) REFERENCES hosts(id) ON DELETE SET NULL
      );
      CREATE TABLE ai_messages (
        id TEXT PRIMARY KEY,
        conversation_id TEXT NOT NULL,
        role TEXT NOT NULL CHECK (role IN ('user', 'assistant')),
        content TEXT NOT NULL,
        model TEXT,
        provider_name TEXT,
        host_id TEXT,
        context_type TEXT,
        created_at TEXT NOT NULL,
        FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE CASCADE,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE SET NULL
      );
      CREATE TABLE ai_usage_records (
        id TEXT PRIMARY KEY,
        conversation_id TEXT,
        message_id TEXT,
        provider TEXT,
        model TEXT,
        prompt_tokens INTEGER,
        completion_tokens INTEGER,
        total_tokens INTEGER,
        latency_ms INTEGER,
        streaming INTEGER NOT NULL DEFAULT 0 CHECK (streaming IN (0, 1)),
        vision INTEGER NOT NULL DEFAULT 0 CHECK (vision IN (0, 1)),
        success INTEGER NOT NULL DEFAULT 0 CHECK (success IN (0, 1)),
        error_code TEXT,
        created_at TEXT NOT NULL,
        FOREIGN KEY (conversation_id) REFERENCES ai_conversations(id) ON DELETE CASCADE,
        FOREIGN KEY (message_id) REFERENCES ai_messages(id) ON DELETE SET NULL
      );
      CREATE INDEX idx_ai_conversations_user_updated ON ai_conversations(created_by_user_id, updated_at DESC);
      CREATE INDEX idx_ai_messages_conversation_created ON ai_messages(conversation_id, created_at, id);
      CREATE INDEX idx_ai_usage_created ON ai_usage_records(created_at);
      CREATE INDEX idx_ai_usage_conversation ON ai_usage_records(conversation_id, created_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [6, 'v1.7-ai-operations-assistant-schema', now()]);
  });
  const sshSessionsApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [7]);
  if (!sshSessionsApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE ssh_sessions (
        id TEXT PRIMARY KEY,
        user_id TEXT,
        username TEXT NOT NULL,
        host_id TEXT NOT NULL,
        host_name TEXT NOT NULL DEFAULT '',
        host_address TEXT NOT NULL DEFAULT '',
        host_os TEXT NOT NULL DEFAULT '',
        host_environment TEXT NOT NULL DEFAULT '',
        host_monitor_type TEXT NOT NULL DEFAULT '',
        ssh_port INTEGER,
        connected_at TEXT NOT NULL,
        disconnected_at TEXT,
        duration_seconds INTEGER,
        result TEXT NOT NULL CHECK (result IN ('success', 'failed', 'disconnected')),
        disconnect_reason TEXT,
        created_at TEXT NOT NULL
      );
      CREATE INDEX idx_ssh_sessions_connected ON ssh_sessions(connected_at DESC);
      CREATE INDEX idx_ssh_sessions_host_connected ON ssh_sessions(host_id, connected_at DESC);
      CREATE INDEX idx_ssh_sessions_user_connected ON ssh_sessions(username, connected_at DESC);
      CREATE INDEX idx_ssh_sessions_closed ON ssh_sessions(disconnected_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [7, 'v1.8-ssh-session-history-schema', now()]);
  });
  const sshSessionOwnersApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [8]);
  if (!sshSessionOwnersApplied) await database.transaction(async tx => {
    await tx.exec(`
      ALTER TABLE ssh_sessions ADD COLUMN panel_username TEXT NOT NULL DEFAULT '';
      CREATE INDEX idx_ssh_sessions_panel_user_connected ON ssh_sessions(panel_username, connected_at DESC);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [8, 'v1.8-ssh-session-owner-schema', now()]);
  });
  const agentConnectivityApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [9]);
  if (!agentConnectivityApplied) await database.transaction(async tx => {
    await tx.exec(`
      ALTER TABLE hosts ADD COLUMN connection_mode TEXT NOT NULL DEFAULT 'direct' CHECK (connection_mode IN ('direct', 'agent'));
      CREATE TABLE agents (
        agent_id TEXT PRIMARY KEY,
        host_id TEXT NOT NULL UNIQUE,
        credential_hash TEXT NOT NULL,
        registration_hash TEXT,
        registration_expires_at TEXT,
        registration_used_at TEXT,
        version TEXT NOT NULL DEFAULT '',
        last_heartbeat_at TEXT,
        connection_status TEXT NOT NULL DEFAULT 'offline' CHECK (connection_status IN ('online', 'offline')),
        identity_json TEXT NOT NULL DEFAULT '{}',
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE
      );
      CREATE INDEX idx_agents_host ON agents(host_id);
      CREATE INDEX idx_agents_heartbeat ON agents(last_heartbeat_at);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [9, 'v2.1-agent-connectivity-schema', now()]);
  });
  const userAccessApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [10]);
  if (!userAccessApplied) await database.transaction(async tx => {
    await tx.exec(`
      CREATE TABLE users (
        id TEXT PRIMARY KEY,
        username TEXT NOT NULL UNIQUE COLLATE NOCASE,
        role TEXT NOT NULL CHECK (role IN ('admin', 'member')),
        password_salt TEXT NOT NULL,
        password_hash TEXT NOT NULL,
        enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0, 1)),
        created_at TEXT NOT NULL,
        updated_at TEXT NOT NULL
      );
      CREATE TABLE user_host_access (
        user_id TEXT NOT NULL,
        host_id TEXT NOT NULL,
        created_at TEXT NOT NULL,
        PRIMARY KEY (user_id, host_id),
        FOREIGN KEY (user_id) REFERENCES users(id) ON DELETE CASCADE,
        FOREIGN KEY (host_id) REFERENCES hosts(id) ON DELETE CASCADE
      );
      CREATE INDEX idx_users_username ON users(username);
      CREATE INDEX idx_user_host_access_host ON user_host_access(host_id, user_id);
    `);
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [10, 'v3.0.8-user-host-access-schema', now()]);
  });
  const agentMetricsApplied = await database.get('SELECT version FROM schema_migrations WHERE version = ?', [11]);
  if (!agentMetricsApplied) await database.transaction(async tx => {
    await tx.exec("ALTER TABLE agents ADD COLUMN metrics_json TEXT NOT NULL DEFAULT '{}';");
    await tx.run('INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)', [11, 'v3.0.8-agent-process-snapshot', now()]);
  });
}

function backupLegacyFile(file) {
  const backup = `${file}.bak-v1.3`;
  if (!fs.existsSync(backup)) fs.copyFileSync(file, backup, fs.constants.COPYFILE_EXCL);
  return backup;
}

function parseLegacyAssets(file) {
  let parsed;
  try { parsed = JSON.parse(fs.readFileSync(file, 'utf8')); }
  catch (error) { throw new Error('Legacy Host asset data is unreadable'); }
  if (!parsed || !Array.isArray(parsed.hosts) || !Array.isArray(parsed.credentials)) throw new Error('Legacy Host asset data is invalid');
  return parsed;
}

async function migrateLegacyAssets(database, legacyAssetPath) {
  const completed = await database.get('SELECT name FROM data_migrations WHERE name = ?', ['v1.2-json-to-sqlite']);
  if (completed) return { migrated: false, reason: 'already-complete' };
  if (!fs.existsSync(legacyAssetPath)) {
    await database.run('INSERT INTO data_migrations (name, applied_at) VALUES (?, ?)', ['v1.2-json-to-sqlite', now()]);
    return { migrated: false, reason: 'no-legacy-data' };
  }
  backupLegacyFile(legacyAssetPath);
  const legacy = parseLegacyAssets(legacyAssetPath);
  await database.transaction(async tx => {
    for (const credential of legacy.credentials) {
      if (!credential?.id || !credential?.name || !credential?.username || (!credential.encryptedPassword && !credential.encryptedPrivateKey)) throw new Error('Legacy Credential data is invalid');
      await tx.run(`INSERT INTO credentials (id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, created_at, updated_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, [credential.id, credential.name, credential.type || 'ssh', credential.username, credential.encryptedPassword ? JSON.stringify(credential.encryptedPassword) : null, credential.encryptedPrivateKey ? JSON.stringify(credential.encryptedPrivateKey) : null, credential.encryptionVersion || 1, credential.createdAt || now(), credential.updatedAt || credential.createdAt || now()]);
    }
    for (const host of legacy.hosts) {
      if (!host?.id || !host?.name || !host?.address || !host?.credentialId) throw new Error('Legacy Host data is invalid');
      await tx.run(`INSERT INTO hosts (id, name, address, ssh_port, rdp_port, os, environment, monitor_type, credential_id, enabled, created_at, updated_at, migration_source_id)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, [host.id, host.name, host.address, host.sshPort || 22, host.rdpPort || 3389, host.os || 'linux', host.environment || 'physical', host.monitorType || 'auto', host.credentialId, host.enabled === false ? 0 : 1, host.createdAt || now(), host.updatedAt || host.createdAt || now(), host.migrationSourceId || null]);
      if (host.migrationSourceId) await tx.run('INSERT INTO migration_mappings (source_type, source_id, target_type, target_id, created_at) VALUES (?, ?, ?, ?, ?)', ['legacy_browser_host', host.migrationSourceId, 'host', host.id, host.createdAt || now()]);
    }
    await tx.run('INSERT INTO data_migrations (name, applied_at) VALUES (?, ?)', ['v1.2-json-to-sqlite', now()]);
  });
  return { migrated: true, backup: `${legacyAssetPath}.bak-v1.3` };
}

async function initDatabase(options = {}) {
  const paths = resolvePaths(options);
  fs.mkdirSync(paths.dataDir, { recursive: true, mode: 0o700 });
  const database = await openDatabase(paths);
  try { await applySchema(database); await migrateLegacyAssets(database, paths.legacyAssetPath); }
  catch (error) { await database.close().catch(() => {}); throw error; }
  if (options.application !== false) applicationDatabase = database;
  return database;
}

function getDatabase() {
  if (!applicationDatabase) throw new Error('Database is not initialized');
  return applicationDatabase;
}

async function closeDatabase(database = applicationDatabase) {
  if (!database) return;
  await database.close();
  if (database === applicationDatabase) applicationDatabase = null;
}

module.exports = { initDatabase, getDatabase, closeDatabase, resolvePaths, migrateLegacyAssets };
