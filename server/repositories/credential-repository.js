'use strict';

/** Canonical encrypted Credential repository. Public reads never expose blobs. */
const crypto = require('crypto');
const { encryptCredentialSecret } = require('../services/credential-crypto');
function publicCredential(item) { return { id: item.id, name: item.name, type: item.type, username: item.username, hasPassword: Boolean(item.encryptedPassword), hasPrivateKey: Boolean(item.encryptedPrivateKey), createdAt: item.createdAt, updatedAt: item.updatedAt }; }
function normalize(input = {}, existing = {}, env) {
  const username = String(input.username ?? existing.username ?? '').trim();
  const name = String(input.name ?? existing.name ?? username).trim();
  const type = String(input.type ?? existing.type ?? 'ssh').trim().toLowerCase();
  if (!username || !name || name.length > 120 || !['ssh', 'rdp', 'ssh-password', 'ssh-key', 'rdp-password'].includes(type)) throw new Error('Credential metadata is invalid');
  const password = Object.prototype.hasOwnProperty.call(input, 'password') ? String(input.password || '') : undefined;
  const privateKey = Object.prototype.hasOwnProperty.call(input, 'privateKey') ? String(input.privateKey || '') : undefined;
  const encryptedPassword = input.clearPassword ? null : password === undefined ? existing.encryptedPassword || null : encryptCredentialSecret(password, env);
  const encryptedPrivateKey = input.clearPrivateKey ? null : privateKey === undefined ? existing.encryptedPrivateKey || null : encryptCredentialSecret(privateKey, env);
  if (!encryptedPassword && !encryptedPrivateKey) throw new Error('Credential requires a password or private key');
  return { id: existing.id || crypto.randomUUID(), name, type, username, encryptedPassword, encryptedPrivateKey, encryptionVersion: 1, createdAt: existing.createdAt || new Date().toISOString(), updatedAt: new Date().toISOString() };
}
function createCredentialRepository(store, env = process.env) {
  const list = () => store.read().credentials.map(publicCredential);
  const getPublic = id => { const item = store.read().credentials.find(row => row.id === id); return item ? publicCredential(item) : null; };
  const getInternal = id => store.read().credentials.find(row => row.id === id) || null;
  const create = input => store.mutate(data => { const item = normalize(input, {}, env); data.credentials.push(item); return publicCredential(item); });
  const createInData = (data, input) => { const item = normalize(input, {}, env); data.credentials.push(item); return item; };
  const update = (id, input) => store.mutate(data => { const index = data.credentials.findIndex(row => row.id === id); if (index < 0) throw new Error('Credential does not exist'); const item = normalize(input, data.credentials[index], env); data.credentials[index] = item; return publicCredential(item); });
  const remove = id => store.mutate(data => { const usageCount = data.hosts.filter(host => host.credentialId === id).length; if (usageCount) { const error = new Error('Credential is in use'); error.code = 'CREDENTIAL_IN_USE'; error.usageCount = usageCount; throw error; } const index = data.credentials.findIndex(row => row.id === id); if (index < 0) throw new Error('Credential does not exist'); const [item] = data.credentials.splice(index, 1); return publicCredential(item); });
  return { list, getPublic, getInternal, create, createInData, update, remove, publicCredential, normalize };
}
module.exports = { createCredentialRepository, publicCredential };
