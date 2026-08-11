'use strict';

const crypto = require('crypto');
const net = require('net');

function normalizeRemoteDesktopTarget(host = {}) {
  const targetHost = String(host.host || '').trim();
  const protocol = String(host.protocol || 'rdp').toLowerCase();
  const targetPort = Number(host.port || (protocol === 'rdp' ? 3389 : protocol === 'vnc' ? 5900 : 22));
  if (!['rdp', 'vnc', 'ssh'].includes(protocol)) throw new Error('不支持的远程桌面协议');
  if (!targetHost || !/^[a-zA-Z0-9._:[\]-]+$/.test(targetHost) || !Number.isInteger(targetPort) || targetPort < 1 || targetPort > 65535) throw new Error('远程桌面目标无效');
  return { host: targetHost, port: targetPort, protocol };
}

/**
 * Remote desktop integration boundary. RDP credentials remain in server
 * memory and are passed only inside Guacamole's short-lived encrypted JSON
 * token; they are never logged or placed in a plaintext browser URL.
 */
function readRemoteDesktopConfig(env = process.env) {
  const raw = String(env.REMOTE_DESKTOP_URL || '').trim();
  if (!raw) return { enabled: false, provider: 'guacamole', url: '', protocol: 'rdp' };
  let url;
  try { url = new URL(raw); } catch { throw new Error('远程桌面网关地址无效'); }
  if (url.username || url.password) throw new Error('远程桌面网关地址不能包含凭据');
  if (!['http:', 'https:'].includes(url.protocol) || (env.NODE_ENV === 'production' && url.protocol !== 'https:')) {
    throw new Error('生产环境远程桌面网关必须使用 HTTPS');
  }
  url.search = '';
  url.hash = '';
  const enabled = env.REMOTE_DESKTOP_ENABLED !== 'false';
  const jsonSecret = String(env.GUACAMOLE_JSON_SECRET || '').trim();
  if (enabled && !/^[a-fA-F0-9]{32}$/.test(jsonSecret)) throw new Error('Guacamole JSON 认证密钥必须是 32 位十六进制');
  return {
    enabled,
    provider: String(env.REMOTE_DESKTOP_PROVIDER || 'guacamole-json').trim().toLowerCase(),
    url: url.toString().replace(/\/$/, ''),
    protocol: String(env.REMOTE_DESKTOP_PROTOCOL || 'rdp').trim().toLowerCase(),
    jsonSecret,
    tokenTtlMs: Math.max(15_000, Math.min(120_000, Number(env.GUACAMOLE_JSON_TOKEN_TTL_MS || 60_000))),
  };
}

function createGuacamoleJsonToken(secretHex, payload) {
  if (!/^[a-fA-F0-9]{32}$/.test(String(secretHex || ''))) throw new Error('Guacamole JSON 认证密钥无效');
  const key = Buffer.from(secretHex, 'hex');
  const json = Buffer.from(JSON.stringify(payload), 'utf8');
  const signature = crypto.createHmac('sha256', key).update(json).digest();
  const cipher = crypto.createCipheriv('aes-128-cbc', key, Buffer.alloc(16));
  return Buffer.concat([cipher.update(Buffer.concat([signature, json])), cipher.final()]).toString('base64');
}

function probeRemoteDesktopTarget(input, connect = net.createConnection) {
  return new Promise(resolve => {
    let target;
    try { target = normalizeRemoteDesktopTarget({ ...input, protocol: input?.protocol || 'rdp' }); }
    catch (error) { return resolve({ success: false, message: error.message }); }
    let settled = false;
    const socket = connect({ host: target.host, port: target.port });
    const finish = result => { if (settled) return; settled = true; socket.destroy(); resolve(result); };
    socket.setTimeout(5000);
    socket.once('connect', () => finish({ success: true, message: `RDP 目标端口可达 → ${target.host}:${target.port}` }));
    socket.once('timeout', () => finish({ success: false, message: 'RDP 目标连接超时' }));
    socket.once('error', error => finish({ success: false, message: `RDP 目标不可达: ${error.message}` }));
  });
}

function buildRemoteDesktopLaunch(config, host = {}, identity = {}) {
  if (!config?.enabled || !config.url) throw new Error('远程桌面网关尚未配置');
  const url = new URL(config.url);
  const target = normalizeRemoteDesktopTarget({ ...host, protocol: host.protocol || config.protocol });
  const { host: targetHost, port: targetPort, protocol } = target;
  const password = String(host.password || '');
  if (protocol === 'rdp' && !password) throw new Error('RDP 连接需要密码凭据');
  const connectionName = `${protocol.toUpperCase()} ${targetHost}`;
  const parameters = {
    hostname: targetHost,
    port: String(targetPort),
    username: String(host.username || '').slice(0, 64),
  };
  if (password) parameters.password = password;
  if (protocol === 'rdp') parameters.security = 'nla';
  const data = createGuacamoleJsonToken(config.jsonSecret, {
    username: String(identity.username || 'panel-admin').slice(0, 64),
    expires: Date.now() + Number(config.tokenTtlMs || 60_000),
    connections: { [connectionName]: { protocol, parameters } },
  });
  url.searchParams.set('data', data);
  return url.toString();
}

module.exports = { readRemoteDesktopConfig, buildRemoteDesktopLaunch, createGuacamoleJsonToken, probeRemoteDesktopTarget, normalizeRemoteDesktopTarget };
