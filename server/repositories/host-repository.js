'use strict';

/** Canonical SQLite Host metadata repository. Credentials are referenced by ID only. */
const crypto = require('crypto');
function validPort(value, fallback) { const port = Number(value ?? fallback); if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Host port is invalid'); return port; }
function normalizeHost(input = {}, existing = {}) {
  const address = String(input.address ?? input.host ?? existing.address ?? '').trim();
  const name = String(input.name ?? existing.name ?? address).trim();
  if (!address || !/^[a-zA-Z0-9._:[\]-]+$/.test(address) || !name || name.length > 120) throw new Error('Host metadata is invalid');
  const connectionMode = String(input.connectionMode ?? existing.connectionMode ?? 'direct').toLowerCase();
  if (!['direct', 'agent'].includes(connectionMode)) throw new Error('Host connection mode is invalid');
  return { id: existing.id || input.id || crypto.randomUUID(), name, address, sshPort: validPort(input.sshPort ?? input.port, existing.sshPort || 22), rdpPort: validPort(input.rdpPort ?? input.desktopPort, existing.rdpPort || 3389), os: String(input.os ?? input.platform ?? existing.os ?? 'linux').toLowerCase() === 'windows' ? 'windows' : 'linux', environment: String(input.environment ?? existing.environment ?? 'physical').slice(0, 64), monitorType: ['auto', 'ssh', 'prometheus', 'none'].includes(String(input.monitorType ?? input.monitorBackend ?? existing.monitorType ?? 'auto')) ? String(input.monitorType ?? input.monitorBackend ?? existing.monitorType ?? 'auto') : 'auto', connectionMode, credentialId: String(input.credentialId ?? existing.credentialId ?? ''), enabled: input.enabled === undefined ? existing.enabled !== false : Boolean(input.enabled), createdAt: existing.createdAt || input.createdAt || new Date().toISOString(), updatedAt: input.updatedAt || new Date().toISOString(), migrationSourceId: existing.migrationSourceId || String(input.migrationSourceId || '') };
}
function rowToHost(row) { return row ? { id: row.id, name: row.name, address: row.address, sshPort: row.ssh_port, rdpPort: row.rdp_port, os: row.os, environment: row.environment, monitorType: row.monitor_type, connectionMode: row.connection_mode || 'direct', credentialId: row.credential_id, enabled: Boolean(row.enabled), createdAt: row.created_at, updatedAt: row.updated_at, migrationSourceId: row.migration_source_id || '' } : null; }
function createHostRepository(database) {
  const select = 'SELECT id, name, address, ssh_port, rdp_port, os, environment, monitor_type, connection_mode, credential_id, enabled, created_at, updated_at, migration_source_id FROM hosts';
  const list = async () => (await database.all(`${select} ORDER BY name COLLATE NOCASE, id`)).map(rowToHost);
  const get = async (id, source = database) => rowToHost(await source.get(`${select} WHERE id = ?`, [String(id)]));
  async function create(input, tx = database) { const host = normalizeHost(input); const credential = await tx.get('SELECT id FROM credentials WHERE id = ?', [host.credentialId]); if (!credential) throw new Error('Credential does not exist'); await tx.run('INSERT INTO hosts (id, name, address, ssh_port, rdp_port, os, environment, monitor_type, connection_mode, credential_id, enabled, created_at, updated_at, migration_source_id) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)', [host.id, host.name, host.address, host.sshPort, host.rdpPort, host.os, host.environment, host.monitorType, host.connectionMode, host.credentialId, host.enabled ? 1 : 0, host.createdAt, host.updatedAt, host.migrationSourceId || null]); return host; }
  async function update(id, input) { return database.transaction(async tx => { const existing = rowToHost(await tx.get(`${select} WHERE id = ?`, [String(id)])); if (!existing) throw new Error('Host does not exist'); const host = normalizeHost({ ...existing, ...input, id: existing.id }, existing); const credential = await tx.get('SELECT id FROM credentials WHERE id = ?', [host.credentialId]); if (!credential) throw new Error('Credential does not exist'); await tx.run('UPDATE hosts SET name = ?, address = ?, ssh_port = ?, rdp_port = ?, os = ?, environment = ?, monitor_type = ?, connection_mode = ?, credential_id = ?, enabled = ?, updated_at = ?, migration_source_id = ? WHERE id = ?', [host.name, host.address, host.sshPort, host.rdpPort, host.os, host.environment, host.monitorType, host.connectionMode, host.credentialId, host.enabled ? 1 : 0, host.updatedAt, host.migrationSourceId || null, host.id]); return host; }); }
  async function remove(id, source = null) {
    const removeFrom = async tx => { const host = rowToHost(await tx.get(`${select} WHERE id = ?`, [String(id)])); if (!host) throw new Error('Host does not exist'); await tx.run('DELETE FROM hosts WHERE id = ?', [host.id]); return host; };
    return source ? removeFrom(source) : database.transaction(removeFrom);
  }
  return { list, get, create, update, remove, normalizeHost };
}
module.exports = { createHostRepository, normalizeHost };
