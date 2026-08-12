'use strict';

/** Server-side AES-256-GCM protection for Host Credential secrets. */
const crypto = require('crypto');

function credentialKey(env = process.env) {
  const source = String(env.PANEL_CREDENTIAL_ENCRYPTION_KEY || '').trim();
  if (!source) throw new Error('Credential storage unavailable: PANEL_CREDENTIAL_ENCRYPTION_KEY is required');
  const key = Buffer.from(source, 'base64');
  if (key.length !== 32 || key.toString('base64') !== source) throw new Error('Credential storage unavailable: PANEL_CREDENTIAL_ENCRYPTION_KEY must be a Base64-encoded 32-byte key');
  return key;
}

function isCredentialStorageAvailable(env = process.env) {
  try { credentialKey(env); return true; } catch { return false; }
}

function encryptCredentialSecret(value, env = process.env) {
  const plaintext = String(value ?? '');
  if (!plaintext) return null;
  const iv = crypto.randomBytes(12);
  const cipher = crypto.createCipheriv('aes-256-gcm', credentialKey(env), iv);
  const ciphertext = Buffer.concat([cipher.update(plaintext, 'utf8'), cipher.final()]);
  return { version: 1, algorithm: 'aes-256-gcm', iv: iv.toString('base64'), ciphertext: ciphertext.toString('base64'), tag: cipher.getAuthTag().toString('base64') };
}

function decryptCredentialSecret(payload, env = process.env) {
  if (!payload) return '';
  if (payload.version !== 1 || payload.algorithm !== 'aes-256-gcm') throw new Error('Unsupported credential encryption payload');
  const decipher = crypto.createDecipheriv('aes-256-gcm', credentialKey(env), Buffer.from(payload.iv, 'base64'));
  decipher.setAuthTag(Buffer.from(payload.tag, 'base64'));
  return Buffer.concat([decipher.update(Buffer.from(payload.ciphertext, 'base64')), decipher.final()]).toString('utf8');
}

/** Encrypts a panel-owned integration secret without giving it SSH credential semantics. */
function encryptApplicationSecret(value, env = process.env) { return encryptCredentialSecret(value, env); }
/** Decrypts a panel-owned integration secret. */
function decryptApplicationSecret(payload, env = process.env) { return decryptCredentialSecret(payload, env); }

module.exports = { credentialKey, isCredentialStorageAvailable, encryptCredentialSecret, decryptCredentialSecret, encryptApplicationSecret, decryptApplicationSecret };
