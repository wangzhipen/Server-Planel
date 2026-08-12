'use strict';

/** Short-lived user-bound connection tickets with host and purpose binding. */
const crypto = require('crypto');
function normalizeCapability(value) { const capability = String(value || '').toLowerCase(); if (!['ssh', 'rdp'].includes(capability)) throw new Error('Invalid connection capability'); return capability; }
function createConnectionTicketStore(normalizeConfig, options = {}) {
  if (typeof normalizeConfig !== 'function') throw new TypeError('Missing connection config validator');
  const entries = new Map(); const ttlMs = Number(options.ttlMs) || 15 * 60 * 1000;
  function issueWithMetadata(user, input, capability, metadata = {}) {
    const normalizedCapability = normalizeCapability(capability); const base = normalizeConfig(input); const desktopPort = Number(input?.desktopPort || 3389);
    if (normalizedCapability === 'rdp' && (!Number.isInteger(desktopPort) || desktopPort < 1 || desktopPort > 65535)) throw new Error('Invalid RDP port');
    const monitorBackend = ['auto', 'ssh', 'prometheus'].includes(String(input?.monitorBackend || 'auto')) ? String(input.monitorBackend || 'auto') : 'auto';
    const config = { ...base, platform: String(input?.platform || 'linux').toLowerCase() === 'windows' ? 'windows' : 'linux', monitorBackend, desktopPort: normalizedCapability === 'rdp' ? desktopPort : undefined };
    const ticket = crypto.randomBytes(24).toString('base64url'); const expiresAt = Date.now() + ttlMs;
    entries.set(ticket, { username: user?.username || '', capability: normalizedCapability, hostId: String(metadata.hostId || input?.hostId || ''), purpose: String(metadata.purpose || capability), oneTime: Boolean(metadata.oneTime), config, expiresAt });
    return { ticket, expiresAt };
  }
  function issue(user, input, capability, metadata) { return issueWithMetadata(user, input, capability, metadata).ticket; }
  function get(user, ticket, requested = {}, requiredCapability = 'ssh') {
    const key = String(ticket || ''); const entry = entries.get(key);
    if (!entry || entry.expiresAt < Date.now()) { if (entry) entries.delete(key); throw new Error('Connection ticket expired'); }
    const capability = normalizeCapability(requiredCapability);
    if (entry.username !== (user?.username || '')) throw new Error('\u4e3b\u673a\u8fde\u63a5\u7968\u636e\u4e0d\u5c5e\u4e8e\u5f53\u524d\u7528\u6237');
    if (entry.capability !== capability) throw new Error(`\u5f53\u524d\u4e3b\u673a\u5c1a\u672a\u9a8c\u8bc1 ${capability.toUpperCase()} \u7ba1\u7406\u901a\u9053`);
    if (requested.hostId && entry.hostId !== String(requested.hostId)) throw new Error('Ticket host binding mismatch');
    if (requested.purpose && entry.purpose !== String(requested.purpose)) throw new Error('Ticket purpose mismatch');
    if (requested.host && String(requested.host) !== entry.config.host) throw new Error('\u76ee\u6807\u4e3b\u673a\u4e0e\u5df2\u9a8c\u8bc1\u4e3b\u673a\u4e0d\u4e00\u81f4');
    if (requested.username && String(requested.username) !== entry.config.username) throw new Error('\u76ee\u6807\u7528\u6237\u4e0e\u5df2\u9a8c\u8bc1\u7528\u6237\u4e0d\u4e00\u81f4');
    if (requested.desktopPort && Number(requested.desktopPort) !== Number(entry.config.desktopPort)) throw new Error('\u76ee\u6807 RDP \u7aef\u53e3\u4e0e\u5df2\u9a8c\u8bc1\u7aef\u53e3\u4e0d\u4e00\u81f4');
    if (entry.oneTime) entries.delete(key); return { ...entry.config, hostId: entry.hostId, purpose: entry.purpose };
  }
  function prune(now = Date.now()) { entries.forEach((entry, ticket) => { if (entry.expiresAt < now) entries.delete(ticket); }); }
  return { issue, issueWithMetadata, get, prune };
}
module.exports = { createConnectionTicketStore };
