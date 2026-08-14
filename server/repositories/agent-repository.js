'use strict';

/** Durable Agent registration, heartbeat identity, and credential-hash repository. */
const crypto = require('crypto');

const AGENT_OFFLINE_AFTER_MS = 90 * 1000;
const hashToken = token => crypto.createHash('sha256').update(String(token || '')).digest('hex');
const createToken = () => crypto.randomBytes(32).toString('base64url');
const nowIso = () => new Date().toISOString();

function equalHash(left, right) {
  const first = Buffer.from(String(left || ''), 'utf8');
  const second = Buffer.from(String(right || ''), 'utf8');
  return first.length === second.length && crypto.timingSafeEqual(first, second);
}

function publicAgent(row, now = Date.now()) {
  if (!row) return null;
  const lastHeartbeat = row.last_heartbeat_at || null;
  const online = Boolean(lastHeartbeat) && now - Date.parse(lastHeartbeat) <= AGENT_OFFLINE_AFTER_MS;
  const agentRegistered = Boolean(row.registration_used_at);
  const registrationPending = Boolean(row.registration_hash && !row.registration_used_at && Date.parse(row.registration_expires_at || '') > now);
  return { agentId: row.agent_id, hostId: row.host_id, agentVersion: row.version || '', lastHeartbeat, connectionStatus: online ? 'online' : 'offline', identity: safeIdentity(row.identity_json), metrics: safeMetrics(row.metrics_json), agentRegistered, registrationPending, registrationExpiresAt: registrationPending ? row.registration_expires_at : null };
}

function safeIdentity(raw) {
  try {
    const value = JSON.parse(raw || '{}');
    return { hostname: String(value.hostname || '').slice(0, 255), ipAddress: String(value.ipAddress || '').slice(0, 128), os: String(value.os || '').slice(0, 128), architecture: String(value.architecture || '').slice(0, 128) };
  } catch { return {}; }
}
function safeMetrics(raw) {
  try {
    const value = typeof raw === 'string' ? JSON.parse(raw || '{}') : raw || {};
    const processTop = Array.isArray(value.processTop) ? value.processTop.slice(0, 50).map(item => ({
      pid: Math.max(1, Math.trunc(Number(item.pid) || 0)), user: String(item.user || '').slice(0, 64), name: String(item.name || '').slice(0, 255),
      cpuPercent: Math.max(0, Math.min(100, Number(item.cpuPercent) || 0)), memoryPercent: Math.max(0, Math.min(100, Number(item.memoryPercent) || 0)), memoryBytes: Math.max(0, Math.trunc(Number(item.memoryBytes) || 0)),
    })).filter(item => item.pid && item.name) : [];
    return { processTop };
  } catch { return { processTop: [] }; }
}

function createAgentRepository(database, { now = Date.now } = {}) {
  const select = 'SELECT agent_id, host_id, credential_hash, registration_hash, registration_expires_at, registration_used_at, version, last_heartbeat_at, connection_status, identity_json, metrics_json, created_at, updated_at FROM agents';
  const get = async (agentId, source = database) => source.get(`${select} WHERE agent_id = ?`, [String(agentId || '')]);
  const getByHost = async (hostId, source = database) => getByHostRow(String(hostId || ''), source);
  const getByHostRow = async (hostId, source) => source.get(`${select} WHERE host_id = ?`, [hostId]);

  async function createPending(hostId, source = database, ttlMs = 15 * 60 * 1000) {
    const agentId = crypto.randomUUID();
    const registrationToken = createToken();
    const createdAt = nowIso();
    const expiresAt = new Date(now() + ttlMs).toISOString();
    await source.run(`INSERT INTO agents (agent_id, host_id, credential_hash, registration_hash, registration_expires_at, registration_used_at, version, last_heartbeat_at, connection_status, identity_json, created_at, updated_at)
      VALUES (?, ?, ?, ?, ?, NULL, '', NULL, 'offline', '{}', ?, ?)`, [agentId, String(hostId), hashToken(createToken()), hashToken(registrationToken), expiresAt, createdAt, createdAt]);
    return { agentId, registrationToken, registrationExpiresAt: expiresAt };
  }

  async function issueRegistrationToken(hostId, source = database, ttlMs = 15 * 60 * 1000) {
    const existing = await getByHostRow(String(hostId), source);
    if (!existing) throw new Error('Agent does not exist');
    const registrationToken = createToken(); const expiresAt = new Date(now() + ttlMs).toISOString();
    await source.run('UPDATE agents SET registration_hash = ?, registration_expires_at = ?, registration_used_at = NULL, connection_status = ?, updated_at = ? WHERE host_id = ?', [hashToken(registrationToken), expiresAt, 'offline', nowIso(), String(hostId)]);
    return { agentId: existing.agent_id, registrationToken, registrationExpiresAt: expiresAt };
  }

  async function register({ agentId, registrationToken, version = '', identity = {} }) {
    return database.transaction(async tx => {
      const row = await get(agentId, tx);
      if (!row || !row.registration_hash || row.registration_used_at || Date.parse(row.registration_expires_at || '') < now() || !equalHash(row.registration_hash, hashToken(registrationToken))) {
        const error = new Error('Agent registration token is invalid or expired'); error.code = 'AGENT_REGISTRATION_INVALID'; throw error;
      }
      const agentToken = createToken(); const updatedAt = nowIso();
      await tx.run('UPDATE agents SET credential_hash = ?, registration_hash = NULL, registration_expires_at = NULL, registration_used_at = ?, version = ?, identity_json = ?, updated_at = ? WHERE agent_id = ?', [hashToken(agentToken), updatedAt, String(version || '').slice(0, 128), JSON.stringify(safeIdentity(JSON.stringify(identity))), updatedAt, row.agent_id]);
      return { agentId: row.agent_id, hostId: row.host_id, agentToken };
    });
  }

  async function authenticate(agentId, agentToken) {
    const row = await get(agentId);
    if (!row || !equalHash(row.credential_hash, hashToken(agentToken))) { const error = new Error('Agent credential is invalid'); error.code = 'AGENT_UNAUTHORIZED'; throw error; }
    return publicAgent(row, now());
  }

  async function heartbeat(agentId, { version = '', identity = {}, metrics = null } = {}) {
    const row = await get(agentId); if (!row) throw new Error('Agent does not exist');
    const timestamp = nowIso();
    await database.run('UPDATE agents SET version = ?, last_heartbeat_at = ?, connection_status = ?, identity_json = ?, metrics_json = ?, updated_at = ? WHERE agent_id = ?', [String(version || row.version || '').slice(0, 128), timestamp, 'online', JSON.stringify(safeIdentity(JSON.stringify(identity))), metrics ? JSON.stringify(safeMetrics(metrics)) : row.metrics_json || '{}', timestamp, row.agent_id]);
    return publicAgent(await get(agentId), now());
  }

  async function publicForHost(hostId) { return publicAgent(await getByHost(hostId), now()); }
  return { createPending, issueRegistrationToken, register, authenticate, heartbeat, publicForHost, getByHost, publicAgent, hashToken, AGENT_OFFLINE_AFTER_MS };
}

module.exports = { createAgentRepository, AGENT_OFFLINE_AFTER_MS };
