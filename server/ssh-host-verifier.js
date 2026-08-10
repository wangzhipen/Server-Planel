'use strict';

const crypto = require('crypto');

function parseConfiguredFingerprints() {
  const raw = String(process.env.SSH_HOST_KEY_FINGERPRINTS || '').trim();
  if (!raw) return new Map();
  const entries = new Map();
  for (const item of raw.split(/[;,\n]/)) {
    const separator = item.indexOf('=');
    if (separator < 1) continue;
    const host = item.slice(0, separator).trim();
    const fingerprint = item.slice(separator + 1).trim();
    if (host && fingerprint) entries.set(host, fingerprint);
  }
  return entries;
}

function fingerprintForKey(key) {
  const digest = crypto.createHash('sha256').update(Buffer.isBuffer(key) ? key : Buffer.from(String(key || ''))).digest('base64').replace(/=+$/, '');
  return `SHA256:${digest}`;
}

function createHostVerifier(host, port) {
  const fingerprints = parseConfiguredFingerprints();
  const expected = fingerprints.get(`${host}:${port}`) || fingerprints.get(String(host));
  const required = process.env.REQUIRE_SSH_HOST_KEY === 'true' || process.env.NODE_ENV === 'production';
  return key => {
    const actual = fingerprintForKey(key);
    if (expected) return actual === expected;
    if (required) return false;
    console.warn(`[SSH] no host fingerprint configured for ${host}:${port}; accepting key ${actual}`);
    return true;
  };
}

module.exports = { createHostVerifier, fingerprintForKey, parseConfiguredFingerprints };
