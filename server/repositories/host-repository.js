'use strict';

/** Canonical Host metadata repository. Credentials are referenced by ID only. */
const crypto = require('crypto');
function validPort(value, fallback) { const port = Number(value ?? fallback); if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Host port is invalid'); return port; }
function normalizeHost(input = {}, existing = {}) {
  const address = String(input.address ?? input.host ?? existing.address ?? '').trim();
  const name = String(input.name ?? existing.name ?? address).trim();
  if (!address || !/^[a-zA-Z0-9._:[\]-]+$/.test(address) || !name || name.length > 120) throw new Error('Host metadata is invalid');
  return { id: existing.id || crypto.randomUUID(), name, address, sshPort: validPort(input.sshPort ?? input.port, existing.sshPort || 22), rdpPort: validPort(input.rdpPort ?? input.desktopPort, existing.rdpPort || 3389), os: String(input.os ?? input.platform ?? existing.os ?? 'linux').toLowerCase() === 'windows' ? 'windows' : 'linux', environment: String(input.environment ?? existing.environment ?? 'physical').slice(0, 64), monitorType: ['auto', 'ssh', 'prometheus'].includes(String(input.monitorType ?? input.monitorBackend ?? existing.monitorType ?? 'auto')) ? String(input.monitorType ?? input.monitorBackend ?? existing.monitorType ?? 'auto') : 'auto', credentialId: String(input.credentialId ?? existing.credentialId ?? ''), enabled: input.enabled === undefined ? existing.enabled !== false : Boolean(input.enabled), createdAt: existing.createdAt || new Date().toISOString(), updatedAt: new Date().toISOString(), migrationSourceId: existing.migrationSourceId || String(input.migrationSourceId || '') };
}
function createHostRepository(store) {
  const list = () => store.read().hosts.map(item => ({ ...item }));
  const get = id => store.read().hosts.find(item => item.id === id) || null;
  const create = input => store.mutate(data => { const host = normalizeHost(input); if (!data.credentials.some(item => item.id === host.credentialId)) throw new Error('Credential does not exist'); data.hosts.push(host); return host; });
  const createInData = (data, input) => { const host = normalizeHost(input); if (!data.credentials.some(item => item.id === host.credentialId)) throw new Error('Credential does not exist'); data.hosts.push(host); return host; };
  const update = (id, input) => store.mutate(data => { const index = data.hosts.findIndex(item => item.id === id); if (index < 0) throw new Error('Host does not exist'); const host = normalizeHost({ ...data.hosts[index], ...input }, data.hosts[index]); if (!data.credentials.some(item => item.id === host.credentialId)) throw new Error('Credential does not exist'); data.hosts[index] = host; return host; });
  const remove = id => store.mutate(data => { const index = data.hosts.findIndex(item => item.id === id); if (index < 0) throw new Error('Host does not exist'); const [host] = data.hosts.splice(index, 1); return host; });
  return { list, get, create, createInData, update, remove, normalizeHost };
}
module.exports = { createHostRepository, normalizeHost };
