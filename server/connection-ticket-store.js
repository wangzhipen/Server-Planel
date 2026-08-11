'use strict';

const crypto = require('crypto');

function normalizeCapability(value) {
  const capability = String(value || '').toLowerCase();
  if (!['ssh', 'rdp'].includes(capability)) throw new Error('主机连接能力无效');
  return capability;
}

function createConnectionTicketStore(normalizeConfig, options = {}) {
  if (typeof normalizeConfig !== 'function') throw new TypeError('缺少连接配置校验器');
  const entries = new Map();
  const ttlMs = Number(options.ttlMs) || 15 * 60 * 1000;

  function issueWithMetadata(user, input, capability) {
    const normalizedCapability = normalizeCapability(capability);
    const base = normalizeConfig(input);
    const desktopPort = Number(input?.desktopPort || 3389);
    if (normalizedCapability === 'rdp' && (!Number.isInteger(desktopPort) || desktopPort < 1 || desktopPort > 65535)) throw new Error('RDP 端口无效');
    const config = {
      ...base,
      platform: String(input?.platform || 'linux').toLowerCase() === 'windows' ? 'windows' : 'linux',
      desktopPort: normalizedCapability === 'rdp' ? desktopPort : undefined,
    };
    const ticket = crypto.randomBytes(24).toString('base64url');
    const expiresAt = Date.now() + ttlMs;
    entries.set(ticket, { username: user?.username || '', capability: normalizedCapability, config, expiresAt });
    return { ticket, expiresAt };
  }

  function issue(user, input, capability) { return issueWithMetadata(user, input, capability).ticket; }

  function get(user, ticket, requested = {}, requiredCapability = 'ssh') {
    const key = String(ticket || '');
    const entry = entries.get(key);
    if (!entry || entry.expiresAt < Date.now()) {
      if (entry) entries.delete(key);
      throw new Error('主机连接票据已过期，请重新测试连接');
    }
    const capability = normalizeCapability(requiredCapability);
    if (entry.username !== (user?.username || '')) throw new Error('主机连接票据不属于当前用户');
    if (entry.capability !== capability) throw new Error(`当前主机尚未验证 ${capability.toUpperCase()} 管理通道`);
    if (requested.host && String(requested.host) !== entry.config.host) throw new Error('目标主机与已验证主机不一致');
    if (requested.username && String(requested.username) !== entry.config.username) throw new Error('目标用户与已验证主机不一致');
    if (requested.desktopPort && Number(requested.desktopPort) !== Number(entry.config.desktopPort)) throw new Error('RDP 端口与已验证端口不一致');
    return { ...entry.config };
  }

  function prune(now = Date.now()) {
    entries.forEach((entry, ticket) => { if (entry.expiresAt < now) entries.delete(ticket); });
  }

  return { issue, issueWithMetadata, get, prune };
}

module.exports = { createConnectionTicketStore };
