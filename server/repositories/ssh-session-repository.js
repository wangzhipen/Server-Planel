'use strict';

/** Persists non-sensitive SSH session connection metadata for history queries. */

const ALLOWED_RESULTS = new Set(['success', 'failed', 'disconnected']);

function normalizePage(value, fallback, max) {
  const parsed = Number(value);
  return Number.isInteger(parsed) && parsed > 0 ? Math.min(parsed, max) : fallback;
}

function normalizeSession(input = {}) {
  const id = String(input.id || '').trim();
  const hostId = String(input.hostId || '').trim();
  if (!id || !hostId) throw new Error('SSH session identity is required');
  const result = String(input.result || 'success');
  if (!ALLOWED_RESULTS.has(result)) throw new Error('SSH session result is invalid');
  const snapshot = input.hostSnapshot && typeof input.hostSnapshot === 'object' ? input.hostSnapshot : {};
  return {
    id,
    userId: String(input.userId || ''),
    panelUsername: String(input.panelUsername || '').trim(),
    username: String(input.username || ''),
    hostId,
    hostName: String(snapshot.name || input.hostName || '').slice(0, 120),
    hostAddress: String(snapshot.address || input.hostAddress || '').slice(0, 255),
    hostOs: String(snapshot.os || input.hostOs || '').slice(0, 32),
    hostEnvironment: String(snapshot.environment || input.hostEnvironment || '').slice(0, 64),
    hostMonitorType: String(snapshot.monitorType || input.hostMonitorType || '').slice(0, 32),
    sshPort: Number.isInteger(Number(snapshot.sshPort || input.sshPort)) ? Number(snapshot.sshPort || input.sshPort) : null,
    connectedAt: String(input.connectedAt || new Date().toISOString()),
    result,
    disconnectReason: String(input.disconnectReason || '').slice(0, 128),
  };
}

function createSshSessionRepository(database, options = {}) {
  const retentionDays = Math.max(1, Number(options.retentionDays) || 90);
  async function create(input, tx = database) {
    const session = normalizeSession(input);
    await tx.run(`INSERT INTO ssh_sessions
      (id, user_id, panel_username, username, host_id, host_name, host_address, host_os, host_environment, host_monitor_type, ssh_port, connected_at, result, disconnect_reason, created_at)
      VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, [
      session.id, session.userId, session.panelUsername, session.username, session.hostId, session.hostName, session.hostAddress,
      session.hostOs, session.hostEnvironment, session.hostMonitorType, session.sshPort, session.connectedAt,
      session.result, session.disconnectReason || null, new Date().toISOString(),
    ]);
    return session;
  }
  async function finish(id, input = {}) {
    const result = String(input.result || 'disconnected');
    if (!ALLOWED_RESULTS.has(result)) throw new Error('SSH session result is invalid');
    const disconnectedAt = String(input.disconnectedAt || new Date().toISOString());
    const duration = Number.isFinite(Number(input.durationSeconds)) ? Math.max(0, Math.floor(Number(input.durationSeconds))) : null;
    const changes = await database.run(`UPDATE ssh_sessions
      SET disconnected_at = COALESCE(disconnected_at, ?), duration_seconds = COALESCE(duration_seconds, ?),
          result = CASE WHEN result = 'failed' OR ? = 'failed' THEN 'failed' ELSE ? END,
          disconnect_reason = COALESCE(disconnect_reason, ?)
      WHERE id = ? AND disconnected_at IS NULL`, [disconnectedAt, duration, result, 'success', String(input.disconnectReason || '').slice(0, 128) || null, String(id)]);
    return changes.changes > 0;
  }
  async function markConnected(id, connectedAt = new Date().toISOString()) {
    const result = await database.run("UPDATE ssh_sessions SET result = 'success', connected_at = ? WHERE id = ? AND disconnected_at IS NULL", [String(connectedAt), String(id)]);
    return result.changes > 0;
  }
  async function list(input = {}) {
    const page = normalizePage(input.page, 1, 1000000);
    const pageSize = normalizePage(input.pageSize || input.limit, 20, 100);
    const where = []; const params = [];
    if (input.hostId) { where.push('host_id = ?'); params.push(String(input.hostId)); }
    if (input.panelUsername) { where.push('panel_username = ?'); params.push(String(input.panelUsername)); }
    const clause = where.length ? `WHERE ${where.join(' AND ')}` : '';
    const total = await database.get(`SELECT COUNT(*) AS count FROM ssh_sessions ${clause}`, params);
    const rows = await database.all(`SELECT id, user_id AS userId, panel_username AS panelUsername, username, host_id AS hostId,
      host_name AS hostName, host_address AS hostAddress, host_os AS hostOs, host_environment AS hostEnvironment,
      host_monitor_type AS hostMonitorType, ssh_port AS sshPort, connected_at AS connectedAt,
      disconnected_at AS disconnectedAt, duration_seconds AS durationSeconds, result,
      disconnect_reason AS disconnectReason FROM ssh_sessions ${clause}
      ORDER BY connected_at DESC, id DESC LIMIT ? OFFSET ?`, [...params, pageSize, (page - 1) * pageSize]);
    return { rows, page, pageSize, total: Number(total?.count || 0) };
  }
  async function prune(now = Date.now()) {
    const cutoff = new Date(now - retentionDays * 24 * 60 * 60 * 1000).toISOString();
    const result = await database.run('DELETE FROM ssh_sessions WHERE disconnected_at IS NOT NULL AND disconnected_at < ?', [cutoff]);
    return result.changes;
  }
  return { create, markConnected, finish, list, prune, normalizeSession, retentionDays };
}

module.exports = { createSshSessionRepository, normalizeSession };
