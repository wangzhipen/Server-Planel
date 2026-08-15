/** 主机列表：元数据持久化，SSH 密码使用当前面板主密码加密。 */
const HOSTS_STORAGE_KEY = 'panel_saved_hosts';
const HostConnectionGuard = createHostActionGuard();
function hostStorageKey() {
  const username = String(AppState.username || 'anonymous').replace(/[^a-zA-Z0-9._-]/g, '_');
  return `${HOSTS_STORAGE_KEY}:${username}`;
}

const HostStore = {
  serverHosts: null,
  refreshError: null,
  refreshPromise: null,
  refreshSequence: 0,
  connectedAt: new Map(),
  reset() {
    this.refreshSequence += 1;
    this.serverHosts = [];
    this.refreshError = null;
    this.refreshPromise = null;
    this.connectedAt.clear();
    EventBus.emit('hosts:changed', []);
  },
  async refreshServer() {
    if (!AppState.isAuthenticated) return [];
    if (this.refreshPromise) return this.refreshPromise;
    const sequence = ++this.refreshSequence;
    const authGeneration = AppState.authGeneration;
    const promise = (async () => {
      try {
        const data = await http.get('/api/hosts');
        if (sequence !== this.refreshSequence || authGeneration !== AppState.authGeneration || !AppState.isAuthenticated) return [];
        this.serverHosts = Array.isArray(data.hosts) ? data.hosts : [];
        EventBus.emit('hosts:changed', this.serverHosts);
        this.refreshError = null;
        return this.serverHosts;
      } catch (error) {
        if (sequence !== this.refreshSequence || authGeneration !== AppState.authGeneration) throw error;
        // Never expose stale browser-only hosts as actionable server assets.
        this.serverHosts = [];
        this.refreshError = error;
        EventBus.emit('hosts:changed', this.serverHosts);
        throw error;
      } finally {
        if (this.refreshPromise === promise) this.refreshPromise = null;
      }
    })();
    this.refreshPromise = promise;
    return promise;
  },
  async issueTicket(id, purpose) {
    const data = await http.post(`/api/hosts/${encodeURIComponent(id)}/tickets`, { purpose });
    return data.ticket;
  },
  migratedKey() { return `panel_migrated_host_ids:${String(AppState.username || 'anonymous')}`; },
  migratedIds() { try { return new Set(JSON.parse(localStorage.getItem(this.migratedKey()) || '[]')); } catch { return new Set(); } },
  markMigrated(id) { const ids = this.migratedIds(); ids.add(id); localStorage.setItem(this.migratedKey(), JSON.stringify([...ids])); },
  async migrateLegacyHost(id) {
    if (!AppState.masterKey) throw new Error('请先解锁旧版服务器凭据，再执行迁移');
    const stored = this.readRaw().find(item => item.id === id);
    if (!stored) throw new Error('未找到旧版服务器配置');
    const config = await this.config(id);
    const data = await http.post('/api/migrations/browser-hosts', {
      legacyHostId: stored.id,
      host: { name: stored.name, address: stored.host, sshPort: stored.port, rdpPort: stored.desktopPort || 3389, os: stored.platform || 'linux', environment: stored.environment || 'physical', monitorType: stored.monitorBackend || 'auto' },
      credential: { name: `${stored.name || stored.host} credential`, type: stored.platform === 'windows' ? 'rdp-password' : (config.privateKey ? 'ssh-key' : 'ssh-password'), username: stored.username, password: config.password || '', privateKey: config.privateKey || '' },
    });
    this.markMigrated(stored.id);
    await this.refreshServer();
    return data;
  },
  migrateLegacy() {
    if (!AppState.username) return;
    try {
      const scopedKey = hostStorageKey();
      if (localStorage.getItem(scopedKey) || !localStorage.getItem(HOSTS_STORAGE_KEY)) return;
      const legacy = JSON.parse(localStorage.getItem(HOSTS_STORAGE_KEY) || '[]');
      if (Array.isArray(legacy)) localStorage.setItem(scopedKey, JSON.stringify(legacy));
    } catch { /* ignore corrupt legacy data */ }
  },
  readRaw() {
    try { const value = JSON.parse(localStorage.getItem(hostStorageKey()) || '[]'); return Array.isArray(value) ? value : []; } catch { return []; }
  },
  writeRaw(hosts) { localStorage.setItem(hostStorageKey(), JSON.stringify(hosts)); },
  list() {
    const source = Array.isArray(this.serverHosts) ? this.serverHosts.map(item => ({ ...item, host: item.address, port: item.sshPort, desktopPort: item.rdpPort, username: item.credential?.username || (item.connectionMode === 'agent' ? 'agent' : ''), platform: item.os, monitorBackend: item.monitorType, connectionMode: item.connectionMode || 'direct', agentId: item.agentId, agentVersion: item.agentVersion, agentIdentity: item.identity || {}, agentRegistered: item.agentRegistered, registrationPending: item.registrationPending, registrationExpiresAt: item.registrationExpiresAt, lastHeartbeat: item.lastHeartbeat, connectionStatus: item.connectionStatus, channelOnline: Boolean(item.channelOnline), lastConnectedAt: this.connectedAt.get(item.id) || '' })) : (AppState.isAuthenticated ? [] : this.readRaw());
    return HostModel.sortHosts(source).map(item => {
      const { password, encryptedPassword, encryptedPrivateKey, privateKey, ...safe } = item;
      return { ...safe, password: '' };
    });
  },
  async save(input) {
    const host = HostModel.normalizeHost(input);
    if (Array.isArray(this.serverHosts)) {
      const existing = HostModel.findEditableHost(this.list(), host.id, host);
      const hostPayload = { name: host.name, address: host.host, sshPort: host.port, rdpPort: host.desktopPort || 3389, os: host.platform || 'linux', environment: host.environment || 'physical', monitorType: host.monitorBackend || 'auto', connectionMode: host.connectionMode || 'direct', ...(host.connectionMode === 'agent' && host.remoteUsername ? { remoteCredential: { username: host.remoteUsername, ...(host.remotePassword ? { password: host.remotePassword } : {}) } } : {}) };
      let createdHostId = '';
      let agentRegistration = null;
      if (existing) {
        if (host.password || host.privateKey) await http.patch(`/api/credentials/${encodeURIComponent(existing.credentialId)}`, { username: host.username, ...(host.password ? { password: host.password } : {}), ...(host.privateKey ? { privateKey: host.privateKey } : {}) });
        await http.patch(`/api/hosts/${encodeURIComponent(existing.id)}`, hostPayload);
        if (host.connectionMode === 'agent') agentRegistration = await http.post(`/api/hosts/${encodeURIComponent(existing.id)}/agent/registration-token`, {});
      } else {
        const result = await http.post('/api/hosts', host.connectionMode === 'agent' ? hostPayload : { ...hostPayload, credential: { name: `${host.name} credential`, type: host.platform === 'windows' ? 'rdp-password' : (host.privateKey ? 'ssh-key' : 'ssh-password'), username: host.username, password: host.password || '', privateKey: host.privateKey || '' } });
        createdHostId = result.host?.id || '';
        agentRegistration = result.agentRegistration || null;
      }
      await this.refreshServer();
      const saved = this.serverHosts.find(item => item.id === existing?.id || item.id === createdHostId || (item.address === host.host && Number(item.sshPort) === host.port && (host.connectionMode === 'agent' || item.credential?.username === host.username)));
      return { ...host, id: saved?.id || host.id, hostId: saved?.id || host.id, password: '', agentRegistration };
    }
    const existing = this.readRaw().find(item => item.id === host.id || (item.host === host.host && Number(item.port) === host.port && item.username === host.username));
    const id = existing?.id || host.id;
    const encryptedPassword = host.password ? await encryptField(host.password) : (existing?.encryptedPassword || '');
    const encryptedPrivateKey = host.privateKey ? await encryptField(host.privateKey) : (existing?.encryptedPrivateKey || '');
    const stored = { id, name: host.name, host: host.host, port: host.port, desktopPort: host.desktopPort || 3389, username: host.username, platform: host.platform || 'linux', environment: host.environment || 'physical', monitorBackend: host.monitorBackend || 'auto', connectionMode: host.connectionMode || 'direct', encryptedPassword, encryptedPrivateKey, createdAt: existing?.createdAt || new Date().toISOString(), lastConnectedAt: existing?.lastConnectedAt || '' };
    const hosts = this.readRaw();
    const index = hosts.findIndex(item => item.id === id);
    if (index >= 0) hosts[index] = { ...hosts[index], ...stored };
    else hosts.push(stored);
    this.writeRaw(hosts.slice(-50));
    return { ...host, id, password: '' };
  },
  async config(id) {
    const serverHost = this.serverHosts?.find(item => item.id === id);
    if (serverHost) return { id: serverHost.id, name: serverHost.name, host: serverHost.address, port: serverHost.sshPort, desktopPort: serverHost.rdpPort, username: serverHost.credential?.username || (serverHost.connectionMode === 'agent' ? 'agent' : ''), platform: serverHost.os, environment: serverHost.environment, monitorBackend: serverHost.monitorType, connectionMode: serverHost.connectionMode || 'direct', remoteCredential: serverHost.remoteCredential || null, agentId: serverHost.agentId, agentVersion: serverHost.agentVersion, agentIdentity: serverHost.identity || {}, agentRegistered: serverHost.agentRegistered, registrationPending: serverHost.registrationPending, registrationExpiresAt: serverHost.registrationExpiresAt, lastHeartbeat: serverHost.lastHeartbeat, connectionStatus: serverHost.connectionStatus, channelOnline: Boolean(serverHost.channelOnline), hostId: serverHost.id, password: '', privateKey: '' };
    const stored = this.readRaw().find(item => item.id === id);
    if (!stored) throw new Error('主机不存在或已移除');
    const password = await decryptField(stored.encryptedPassword || '');
    const result = { id: stored.id, name: stored.name, host: stored.host, port: stored.port, desktopPort: stored.desktopPort || 3389, username: stored.username, platform: stored.platform || 'linux', environment: stored.environment || 'physical', monitorBackend: stored.monitorBackend || 'auto', password };
    if (stored.encryptedPrivateKey) result.privateKey = await decryptField(stored.encryptedPrivateKey);
    return result;
  },
  markConnected(id) {
    if (Array.isArray(this.serverHosts)) { this.connectedAt.set(id, new Date().toISOString()); return; }
    const hosts = this.readRaw();
    const item = hosts.find(host => host.id === id);
    if (!item) return;
    item.lastConnectedAt = new Date().toISOString();
    this.writeRaw(hosts);
  },
  async remove(id) { if (Array.isArray(this.serverHosts)) { await http.delete(`/api/hosts/${encodeURIComponent(id)}`); await this.refreshServer(); return; } this.writeRaw(HostModel.removeHost(this.readRaw(), id)); },
};

function renderHostList() {
  const container = $('#hostList');
  if (!container) return;
  const hosts = HostStore.list();
  const legacyAvailable = HostStore.readRaw().filter(host => !HostStore.migratedIds().has(host.id)).length;
  const emptyState = AppState.isAuthenticated && HostStore.refreshError
    ? `<p class="host-list-empty host-list-empty-error">主机列表加载失败：${escapeHtml(HostStore.refreshError.message || '请稍后重试')}。请刷新页面或重新登录后重试。</p>`
    : `<p class="host-list-empty">${AppState.isAuthenticated ? '当前账号尚未分配服务器' : '暂无保存主机。登录后可管理服务器。'}</p>`;
  container.innerHTML = hosts.length ? hosts.map(host => `
    <article class="host-list-item" data-host-id="${escapeHtml(host.id)}">
      <div class="host-list-main"><span class="host-list-icon">${uiIcon('server')}</span><div><strong>${escapeHtml(host.name)}</strong><small>${escapeHtml(`${host.username}@${host.host}:${host.port}`)} · ${host.platform === 'windows' ? 'Windows' : 'Linux'} · ${host.environment === 'vmware' ? 'VMware VM' : host.environment === 'cloud' ? '云虚拟机' : '普通主机'} · ${host.monitorBackend === 'prometheus' ? 'Prometheus' : host.monitorBackend === 'ssh' ? 'SSH 采样' : '监控自动'}</small></div></div>
      <div class="host-list-meta"><span class="host-status" data-host-status="${escapeHtml(host.id)}">${host.lastConnectedAt ? `最近连接 ${escapeHtml(formatTime(host.lastConnectedAt))}` : '尚未测试'}</span><div class="host-list-actions"><button class="btn btn-secondary btn-sm icon-label" data-host-load="${escapeHtml(host.id)}">${uiIcon('home')}<span>载入</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-test="${escapeHtml(host.id)}">${uiIcon('search')}<span>测试</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-shell="${escapeHtml(host.id)}" ${host.platform === 'windows' ? 'disabled title="Windows WebShell 需要单独验证 OpenSSH 管理通道"' : ''}>${uiIcon('terminal')}<span>WebShell</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-monitor="${escapeHtml(host.id)}">${uiIcon('chart')}<span>监控</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-desktop="${escapeHtml(host.id)}">${uiIcon('server')}<span>远程桌面</span></button><button class="btn btn-secondary btn-sm icon-label file-action-danger" data-host-delete="${escapeHtml(host.id)}" title="删除主机">${uiIcon('trash')}<span>删除</span></button></div></div>
    </article>`).join('') : emptyState;
  hosts.filter(host => host.connectionMode === 'agent').forEach(host => {
    const row = container.querySelector(`[data-host-id="${CSS.escape(host.id)}"]`);
    if (!row) return;
    const icon = row.querySelector('.host-list-icon'); if (icon) icon.innerHTML = uiIcon('bolt');
    const status = row.querySelector('[data-host-status]');
    if (status) { status.className = `host-status ${host.connectionStatus === 'online' ? 'success' : 'error'}`; status.textContent = host.connectionStatus === 'online' ? `Agent 在线 · ${host.lastHeartbeat ? formatTime(host.lastHeartbeat) : '刚刚'}` : 'Agent 待注册或离线'; }
    const shellButton = row.querySelector('[data-host-shell]');
    if (shellButton) { shellButton.disabled = !host.channelOnline; shellButton.title = host.channelOnline ? '通过 Agent 运维通道打开 WebShell' : 'Agent 运维通道离线，请重新执行安装命令升级 Agent'; }
    const desktopButton = row.querySelector('[data-host-desktop]');
    const desktopReady = host.channelOnline && host.remoteCredential?.hasPassword;
    if (desktopButton) { desktopButton.disabled = !desktopReady; desktopButton.title = desktopReady ? '通过 Agent 安全中继打开远程桌面' : host.channelOnline ? '请载入主机并配置远程桌面用户名和密码' : 'Agent 运维通道离线'; }
  });
  if (legacyAvailable) {
    const notice = document.createElement('div');
    notice.className = 'host-migration-notice';
    notice.innerHTML = `<span>${uiIcon('shield')}</span><span>检测到 ${legacyAvailable} 个旧版服务器配置，解锁旧版凭据后可迁移到服务端资产库。</span><button class="btn btn-secondary btn-sm" type="button">迁移</button>`;
    notice.querySelector('button').addEventListener('click', async () => {
      const pending = HostStore.readRaw().filter(host => !HostStore.migratedIds().has(host.id));
      try { for (const host of pending) await HostStore.migrateLegacyHost(host.id); renderHostList(); showToast(`已迁移 ${pending.length} 个旧版服务器配置`, 'success'); }
      catch (error) { showToast(error.message, 'error'); }
    });
    container.prepend(notice);
  }
  container.querySelectorAll('[data-host-test]').forEach(button => button.addEventListener('click', () => { testSavedHost(button.dataset.hostTest).catch(() => {}); }));
  container.querySelectorAll('[data-host-load]').forEach(button => button.addEventListener('click', () => loadSavedHost(button.dataset.hostLoad)));
  container.querySelectorAll('[data-host-shell]').forEach(button => button.addEventListener('click', () => openSavedHostShell(button.dataset.hostShell)));
  container.querySelectorAll('[data-host-monitor]').forEach(button => button.addEventListener('click', () => openSavedHostMonitor(button.dataset.hostMonitor)));
  container.querySelectorAll('[data-host-desktop]').forEach(button => button.addEventListener('click', () => openSavedHostDesktop(button.dataset.hostDesktop)));
  container.querySelectorAll('[data-host-delete]').forEach(button => button.addEventListener('click', () => deleteSavedHost(button.dataset.hostDelete)));
  if (typeof populateMonitorHosts === 'function') populateMonitorHosts();
}

async function loadSavedHost(id) {
  try {
    const cfg = await HostStore.config(id);
    HostContext?.setCurrentHost(id, 'load');
    $('#sshHost').value = cfg.host; $('#sshPort').value = cfg.port; $('#sshDesktopPort').value = cfg.desktopPort || 3389; $('#sshUser').value = cfg.username; $('#sshPlatform').value = cfg.platform || 'linux'; $('#sshEnvironment').value = cfg.environment || 'physical'; $('#sshMonitorBackend').value = cfg.monitorBackend || 'auto'; $('#sshPass').value = cfg.password; $('#sshPrivateKey').value = cfg.privateKey || ''; $('#sshHostName').value = cfg.name || ''; if ($('#agentRemoteUser')) $('#agentRemoteUser').value = cfg.remoteCredential?.username || ''; if ($('#agentRemotePassword')) $('#agentRemotePassword').value = ''; updateConnectionMode(cfg.connectionMode || 'direct'); updatePlatformFields(); if (cfg.connectionMode === 'agent') window.renderAgentStatus?.(cfg);
    AppState.connected = false; AppState.connectionTicket = ''; AppState.connectionTicketExpiresAt = 0; AppState.sshConfig = { host: '', port: 22, desktopPort: 3389, username: '', platform: 'linux', environment: 'physical', monitorBackend: 'auto', password: '', privateKey: '' };
    updateConnIndicator(false); updateUploadAvailability(); EventBus.emit('connection:changed', false); switchTab('connect'); showToast(`已载入 ${cfg.name || cfg.host}，请重新测试连接`, 'info');
  } catch (error) { showToast(error.message, 'error'); }
}

function testSavedHost(id, options = {}) {
  return HostConnectionGuard.run(id, () => executeSavedHostTest(id, options));
}

function deleteSavedHost(id) {
  const host = HostStore.list().find(item => item.id === id);
  if (!host) return;
  showModal({ title: '删除主机', message: `即将删除主机“${host.name}”及其资产引用，并同步删除该主机的监控历史、磁盘样本和监控事件。正在使用的终端会话会阻止此操作，凭据不会自动删除。`, type: 'danger', onConfirm: async () => {
    try {
      await HostStore.remove(id);
      if (AppState.activeHostId === id) { AppState.activeHostId = ''; AppState.connected = false; AppState.connectionTicket = ''; AppState.connectionTicketExpiresAt = 0; updateConnIndicator(false); EventBus.emit('connection:changed', false); }
      renderHostList();
      showToast(`主机“${host.name}”已删除`, 'success');
    } catch (error) { showToast(error.message, 'error'); }
  } });
}

async function executeSavedHostTest(id, options = {}) {
  const status = [...document.querySelectorAll('[data-host-status]')].find(element => element.dataset.hostStatus === id);
  const button = [...document.querySelectorAll('[data-host-test]')].find(element => element.dataset.hostTest === id);
  if (button) button.disabled = true;
  try {
    const cfg = await HostStore.config(id);
    if (status) { status.className = 'host-status testing'; status.textContent = '正在测试…'; }
    const data = await http.post(`/api/hosts/${encodeURIComponent(cfg.hostId || id)}/test`, {});
    if (!data.success) throw new Error(data.message);
    HostStore.markConnected(id);
    AppState.activeHostId = id;
    AppState.connected = true;
    AppState.sshConfig = { ...cfg };
    AppState.connectionTicket = data.connectionTicket || '';
    AppState.connectionTicketExpiresAt = Number(data.connectionTicketExpiresAt) || 0;
    $('#sshHost').value = cfg.host;
    $('#sshPort').value = cfg.port;
    $('#sshDesktopPort').value = cfg.desktopPort || 3389;
    $('#sshUser').value = cfg.username;
    $('#sshPass').value = cfg.password || '';
    $('#sshPrivateKey').value = cfg.privateKey || '';
    $('#sshHostName').value = cfg.name || '';
    $('#sshPlatform').value = cfg.platform || 'linux';
    $('#sshEnvironment').value = cfg.environment || 'physical';
    $('#sshMonitorBackend').value = cfg.monitorBackend || 'auto';
    updateConnectionMode(cfg.connectionMode || 'direct');
    updatePlatformFields();
    if (typeof MonitorState !== 'undefined') MonitorState.setConfig(id, cfg);
    updateConnIndicator(true);
    updateUploadAvailability();
    EventBus.emit('connection:changed', true);
    if (status) { status.className = 'host-status success'; status.textContent = `连接成功 · ${new Date().toLocaleTimeString()}`; }
    if (!options.silent) showToast(`${HostStore.list().find(host => host.id === id)?.name || '主机'} 连接成功`, 'success');
    return cfg;
  } catch (error) {
    if (status) { status.className = 'host-status error'; status.textContent = `测试失败：${error.message}`; }
    if (!options.silent) showToast(`主机测试失败：${error.message}`, 'error');
    throw error;
  } finally {
    if (button?.isConnected) button.disabled = false;
  }
}

async function ensureSavedHostConnection(id) {
  if (isConnectionTicketFresh() && AppState.activeHostId === id) return HostStore.config(id);
  return testSavedHost(id, { silent: true });
}

async function testAllSavedHosts() {
  const hosts = HostStore.list();
  if (!hosts.length) return showToast('暂无保存主机', 'info');
  let results = [];
  try {
    const directHosts = hosts.filter(host => host.connectionMode !== 'agent');
    const agentResults = await Promise.all(hosts.filter(host => host.connectionMode === 'agent').map(async host => ({ id: host.id, ...(await http.post(`/api/hosts/${encodeURIComponent(host.id)}/test`, {})) })));
    const data = directHosts.length ? await http.post('/api/test-connections', { hostIds: directHosts.map(host => host.id) }) : { results: [] };
    results = [...(data.results || []).map(item => ({ ...item, id: item.hostId })), ...agentResults];
    results.forEach(result => {
      if (result.success) HostStore.markConnected(result.id);
      const status = [...document.querySelectorAll('[data-host-status]')].find(element => element.dataset.hostStatus === result.id);
      if (status) { status.className = `host-status ${result.success ? 'success' : 'error'}`; status.textContent = result.success ? `连接成功 · ${new Date().toLocaleTimeString()}` : `测试失败：${result.message}`; }
    });
  } catch (error) {
    showToast(`批量测试失败：${error.message}`, 'error');
    return;
  }
  const passed = results.filter(result => result.success).length;
  showToast(`主机测试完成：${passed}/${hosts.length} 连接成功`, passed ? 'success' : 'error');
  renderHostList();
}

async function openSavedHostShell(id) {
  try {
    const stored = HostStore.list().find(host => host.id === id);
    if (stored?.platform === 'windows' && stored.connectionMode !== 'agent') throw new Error('Windows Direct WebShell 需要单独启用并验证 OpenSSH 管理通道；Agent 主机使用内置运维通道。');
    const cfg = await ensureSavedHostConnection(id);
    switchTab('terminal');
    requestAnimationFrame(() => connectShell(cfg));
  } catch (error) { showToast(error.message || 'WebShell 打开失败', 'error'); }
}

async function openSavedHostMonitor(id) {
  try { const cfg = await ensureSavedHostConnection(id); if (cfg.connectionMode !== 'agent') AppState.connectionTicket = await HostStore.issueTicket(id, 'monitor'); MonitorState.setConfig(id, cfg); switchTab('monitor'); loadMonitor(); } catch { /* 状态已由测试卡片显示 */ }
}

async function openSavedHostDesktop(id) {
  // Open during the user gesture; browsers may block a window opened only after async ticket requests.
  const popup = window.open('about:blank', '_blank', 'noopener,noreferrer');
  if (!popup) return showToast('远程桌面窗口被浏览器拦截，请允许此站点打开新窗口后重试', 'error');
  try {
    const cfg = await ensureSavedHostConnection(id);
		const protocol = cfg.platform === 'windows' ? 'auto' : (cfg.connectionMode === 'agent' ? 'auto' : 'ssh');
		const desktopPort = cfg.platform === 'windows' ? (cfg.desktopPort || 3389) : 22;
		if (cfg.connectionMode === 'agent') {
			const data = await http.post('/api/v4/remote-desktop/connect', { hostId: cfg.hostId || id, protocol });
			if (!data.url) throw new Error('远程桌面能力检测未返回地址');
			const url = new URL('/static/remote-desktop.html', window.location.origin);
			url.searchParams.set('hostId', cfg.hostId || id);
			url.searchParams.set('protocol', data.protocol);
			url.searchParams.set('ws', data.url);
			popup.location.replace(url.toString());
			return;
		}
		const connectionTicket = cfg.connectionMode === 'agent' ? '' : await HostStore.issueTicket(id, 'remote-desktop');
    const data = await http.post('/api/remote-desktop/launch', { connectionTicket, hostId: cfg.hostId || id, protocol, desktopPort });
    if (!data.url) throw new Error('远程桌面网关未返回地址');
    popup.location.replace(data.url);
  } catch (error) {
    popup.close();
    showToast(`远程桌面打开失败：${error.message}`, 'error');
  }
}

async function initHostList() {
  try { await HostStore.refreshServer(); } catch { /* auth restoration retries the server asset sync */ }
  renderHostList();
  $('#btnTestAllHosts')?.addEventListener('click', testAllSavedHosts);
  EventBus.on('auth:changed', async authenticated => {
    if (!authenticated) { HostStore.serverHosts = null; HostStore.refreshError = null; HostStore.connectedAt.clear(); renderHostList(); return; }
    try { await HostStore.refreshServer(); renderHostList(); } catch (error) { showToast(error.message, 'error'); }
  });
}
