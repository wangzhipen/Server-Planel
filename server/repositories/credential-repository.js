'use strict';

/** Canonical encrypted Credential SQLite repository. Public reads never expose blobs. */
const crypto = require('crypto');
const { encryptCredentialSecret } = require('../services/credential-crypto');
function publicCredential(item) { return { id: item.id, name: item.name, type: item.type, username: item.username, hasPassword: Boolean(item.encryptedPassword), hasPrivateKey: Boolean(item.encryptedPrivateKey), createdAt: item.createdAt, updatedAt: item.updatedAt }; }
function rowToInternal(row) { return row ? { id: row.id, name: row.name, type: row.type, username: row.username, encryptedPassword: row.encrypted_password ? JSON.parse(row.encrypted_password) : null, encryptedPrivateKey: row.encrypted_private_key ? JSON.parse(row.encrypted_private_key) : null, encryptionVersion: row.encryption_version, createdAt: row.created_at, updatedAt: row.updated_at } : null; }
function normalize(input = {}, existing = {}, env) {
  const username = String(input.username ?? existing.username ?? '').trim(); const name = String(input.name ?? existing.name ?? username).trim(); const type = String(input.type ?? existing.type ?? 'ssh').trim().toLowerCase();
  if (!username || !name || name.length > 120 || !['ssh', 'rdp', 'ssh-password', 'ssh-key', 'rdp-password', 'agent'].includes(type)) throw new Error('Credential metadata is invalid');
  const password = Object.prototype.hasOwnProperty.call(input, 'password') ? String(input.password || '') : undefined; const privateKey = Object.prototype.hasOwnProperty.call(input, 'privateKey') ? String(input.privateKey || '') : undefined;
  const encryptedPassword = input.clearPassword ? null : password === undefined ? existing.encryptedPassword || null : encryptCredentialSecret(password, env); const encryptedPrivateKey = input.clearPrivateKey ? null : privateKey === undefined ? existing.encryptedPrivateKey || null : encryptCredentialSecret(privateKey, env);
  if (!encryptedPassword && !encryptedPrivateKey && type !== 'agent') throw new Error('Credential requires a password or private key');
  return { id: existing.id || input.id || crypto.randomUUID(), name, type, username, encryptedPassword, encryptedPrivateKey, encryptionVersion: 1, createdAt: existing.createdAt || input.createdAt || new Date().toISOString(), updatedAt: input.updatedAt || new Date().toISOString() };
}
function createCredentialRepository(database, env = process.env) {
  const select = 'SELECT id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, created_at, updated_at FROM credentials';
  const getInternal = async id => rowToInternal(await database.get(`${select} WHERE id = ?`, [String(id)]));
  const getPublic = async id => { const item = await getInternal(id); return item ? publicCredential(item) : null; };
  const list = async () => (await database.all(`${select} ORDER BY name COLLATE NOCASE, id`)).map(row => publicCredential(rowToInternal(row)));
  async function create(input, tx = database) { const item = normalize(input, {}, env); await tx.run('INSERT INTO credentials (id, name, type, username, encrypted_password, encrypted_private_key, encryption_version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)', [item.id, item.name, item.type, item.username, item.encryptedPassword ? JSON.stringify(item.encryptedPassword) : null, item.encryptedPrivateKey ? JSON.stringify(item.encryptedPrivateKey) : null, item.encryptionVersion, item.createdAt, item.updatedAt]); return publicCredential(item); }
  async function update(id, input) { return database.transaction(async tx => { const existing = rowToInternal(await tx.get(`${select} WHERE id = ?`, [String(id)])); if (!existing) throw new Error('Credential does not exist'); const item = normalize({ ...input, id: existing.id }, existing, env); await tx.run('UPDATE credentials SET name = ?, type = ?, username = ?, encrypted_password = ?, encrypted_private_key = ?, encryption_version = ?, updated_at = ? WHERE id = ?', [item.name, item.type, item.username, item.encryptedPassword ? JSON.stringify(item.encryptedPassword) : null, item.encryptedPrivateKey ? JSON.stringify(item.encryptedPrivateKey) : null, item.encryptionVersion, item.updatedAt, item.id]); return publicCredential(item); }); }
  async function remove(id) { return database.transaction(async tx => { const usage = await tx.get('SELECT COUNT(*) AS count FROM hosts WHERE credential_id = ?', [String(id)]); if (usage.count) { const error = new Error('Credential is in use'); error.code = 'CREDENTIAL_IN_USE'; error.usageCount = usage.count; throw error; } const item = rowToInternal(await tx.get(`${select} WHERE id = ?`, [String(id)])); if (!item) throw new Error('Credential does not exist'); await tx.run('DELETE FROM credentials WHERE id = ?', [item.id]); return publicCredential(item); }); }
  return { list, getPublic, getInternal, create, update, remove, publicCredential, normalize };
}
module.exports = { createCredentialRepository, publicCredential };
