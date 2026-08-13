/** 保存主机配置的纯数据模型；密码只在运行时对象中出现，持久化由 hosts.js 加密。 */
(function (root, factory) {
  const api = factory();
  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  root.HostModel = api;
})(typeof window !== 'undefined' ? window : globalThis, () => {
  const HOST_RE = /^[a-zA-Z0-9._:[\]-]+$/;
  const NAME_RE = /^[\p{L}\p{N}._@\-\u4e00-\u9fff ]+$/u;

  function makeId() { return `host-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`; }

  function normalizeHost(input = {}) {
    const host = String(input.host || '').trim();
    const connectionMode = ['direct', 'agent'].includes(String(input.connectionMode || '').toLowerCase()) ? String(input.connectionMode).toLowerCase() : 'direct';
    const username = String(input.username || (connectionMode === 'agent' ? 'agent' : '')).trim();
    const port = Number(input.port || 22);
    if (!host || host.length > 253 || !HOST_RE.test(host)) throw new Error('主机地址格式无效');
    if (!username || username.length > 64 || !/^[a-zA-Z0-9._-]+$/.test(username)) throw new Error('SSH 用户名格式无效');
    if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('SSH 端口无效');
    const name = String(input.name || `${username}@${host}`).trim();
    if (!name || name.length > 80 || !NAME_RE.test(name)) throw new Error('主机名包含非法字符');
    const platform = ['linux', 'windows'].includes(String(input.platform || '').toLowerCase()) ? String(input.platform).toLowerCase() : 'linux';
    const environment = ['physical', 'vmware', 'cloud'].includes(String(input.environment || '').toLowerCase()) ? String(input.environment).toLowerCase() : 'physical';
    const monitorBackend = ['auto', 'prometheus', 'ssh'].includes(String(input.monitorBackend || '').toLowerCase()) ? String(input.monitorBackend).toLowerCase() : 'auto';
    const desktopPort = Number(input.desktopPort || 3389);
    if (!Number.isInteger(desktopPort) || desktopPort < 1 || desktopPort > 65535) throw new Error('RDP 端口无效');
    const result = { id: String(input.id || makeId()), name, host, port, desktopPort, username, platform, environment, monitorBackend, connectionMode, password: typeof input.password === 'string' ? input.password : '' };
    if (connectionMode === 'agent') { result.remoteUsername = String(input.remoteUsername || '').trim(); result.remotePassword = typeof input.remotePassword === 'string' ? input.remotePassword : ''; }
    if (typeof input.privateKey === 'string' && input.privateKey) result.privateKey = input.privateKey;
    if (input.lastConnectedAt) result.lastConnectedAt = String(input.lastConnectedAt);
    if (input.createdAt) result.createdAt = String(input.createdAt);
    return result;
  }

  function upsertHost(hosts, input) {
    const host = normalizeHost(input);
    const list = Array.isArray(hosts) ? hosts.map(item => ({ ...item })) : [];
    const index = list.findIndex(item => item.id === host.id);
    if (index >= 0) list[index] = { ...list[index], ...host };
    else list.push(host);
    return list.slice(-50);
  }

  function removeHost(hosts, id) { return (Array.isArray(hosts) ? hosts : []).filter(item => item.id !== id); }
  function sortHosts(hosts) { return [...(Array.isArray(hosts) ? hosts : [])].sort((a, b) => String(b.lastConnectedAt || b.createdAt || '').localeCompare(String(a.lastConnectedAt || a.createdAt || ''))); }

  function findEditableHost(hosts, activeId, input = {}) {
    const mode = String(input.connectionMode || 'direct').toLowerCase() === 'agent' ? 'agent' : 'direct';
    const list = Array.isArray(hosts) ? hosts : [];
    const active = list.find(item => String(item.id) === String(activeId || '') && String(item.connectionMode || 'direct') === mode);
    if (active) return active;
    return list.find(item => String(item.connectionMode || 'direct') === mode
      && String(item.host || item.address || '') === String(input.host || input.address || '')
      && (mode === 'agent' || (Number(item.port || item.sshPort || 22) === Number(input.port || input.sshPort || 22)
        && String(item.username || item.credential?.username || '') === String(input.username || '')))) || null;
  }

  return { normalizeHost, upsertHost, removeHost, sortHosts, findEditableHost };
});
