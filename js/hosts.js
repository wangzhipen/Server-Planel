/** 主机列表：元数据持久化，SSH 密码使用当前面板主密码加密。 */
const HOSTS_STORAGE_KEY = 'panel_saved_hosts';
const HostConnectionGuard = createHostActionGuard();
function hostStorageKey() {
  const username = String(AppState.username || 'anonymous').replace(/[^a-zA-Z0-9._-]/g, '_');
  return `${HOSTS_STORAGE_KEY}:${username}`;
}

const HostStore = {
  migrateLegacy() {
    if (!AppState.username) return;
    try {
      const scopedKey = hostStorageKey();
      if (localStorage.getItem(scopedKey) || !localStorage.getItem(HOSTS_STORAGE_KEY)) return;
      const legacy = JSON.parse(localStorage.getItem(HOSTS_STORAGE_KEY) || '[]');
      if (Array.isArray(legacy)) localStorage.setItem(scopedKey, JSON.stringify(legacy));
      localStorage.removeItem(HOSTS_STORAGE_KEY);
    } catch { /* ignore corrupt legacy data */ }
  },
  readRaw() {
    try { const value = JSON.parse(localStorage.getItem(hostStorageKey()) || '[]'); return Array.isArray(value) ? value : []; } catch { return []; }
  },
  writeRaw(hosts) { localStorage.setItem(hostStorageKey(), JSON.stringify(hosts)); },
  list() {
    return HostModel.sortHosts(this.readRaw()).map(item => {
      const { password, encryptedPassword, encryptedPrivateKey, privateKey, ...safe } = item;
      return { ...safe, password: '' };
    });
  },
  async save(input) {
    const host = HostModel.normalizeHost(input);
    const existing = this.readRaw().find(item => item.id === host.id || (item.host === host.host && Number(item.port) === host.port && item.username === host.username));
    const id = existing?.id || host.id;
    const encryptedPassword = host.password ? await encryptField(host.password) : (existing?.encryptedPassword || '');
    const encryptedPrivateKey = host.privateKey ? await encryptField(host.privateKey) : (existing?.encryptedPrivateKey || '');
    const stored = { id, name: host.name, host: host.host, port: host.port, desktopPort: host.desktopPort || 3389, username: host.username, platform: host.platform || 'linux', environment: host.environment || 'physical', monitorBackend: host.monitorBackend || 'auto', encryptedPassword, encryptedPrivateKey, createdAt: existing?.createdAt || new Date().toISOString(), lastConnectedAt: existing?.lastConnectedAt || '' };
    const hosts = this.readRaw();
    const index = hosts.findIndex(item => item.id === id);
    if (index >= 0) hosts[index] = { ...hosts[index], ...stored };
    else hosts.push(stored);
    this.writeRaw(hosts.slice(-50));
    return { ...host, id, password: '' };
  },
  async config(id) {
    const stored = this.readRaw().find(item => item.id === id);
    if (!stored) throw new Error('主机不存在或已移除');
    const password = await decryptField(stored.encryptedPassword || '');
    const result = { id: stored.id, name: stored.name, host: stored.host, port: stored.port, desktopPort: stored.desktopPort || 3389, username: stored.username, platform: stored.platform || 'linux', environment: stored.environment || 'physical', monitorBackend: stored.monitorBackend || 'auto', password };
    if (stored.encryptedPrivateKey) result.privateKey = await decryptField(stored.encryptedPrivateKey);
    return result;
  },
  markConnected(id) {
    const hosts = this.readRaw();
    const item = hosts.find(host => host.id === id);
    if (!item) return;
    item.lastConnectedAt = new Date().toISOString();
    this.writeRaw(hosts);
  },
  remove(id) { this.writeRaw(HostModel.removeHost(this.readRaw(), id)); },
};

function renderHostList() {
  const container = $('#hostList');
  if (!container) return;
  const hosts = HostStore.list();
  container.innerHTML = hosts.length ? hosts.map(host => `
    <article class="host-list-item" data-host-id="${escapeHtml(host.id)}">
      <div class="host-list-main"><span class="host-list-icon">${uiIcon('server')}</span><div><strong>${escapeHtml(host.name)}</strong><small>${escapeHtml(`${host.username}@${host.host}:${host.port}`)} · ${host.platform === 'windows' ? 'Windows' : 'Linux'} · ${host.environment === 'vmware' ? 'VMware VM' : host.environment === 'cloud' ? '云虚拟机' : '普通主机'} · ${host.monitorBackend === 'prometheus' ? 'Prometheus' : host.monitorBackend === 'ssh' ? 'SSH 采样' : '监控自动'}</small></div></div>
      <div class="host-list-meta"><span class="host-status" data-host-status="${escapeHtml(host.id)}">${host.lastConnectedAt ? `最近连接 ${escapeHtml(formatTime(host.lastConnectedAt))}` : '尚未测试'}</span><div class="host-list-actions"><button class="btn btn-secondary btn-sm icon-label" data-host-load="${escapeHtml(host.id)}">${uiIcon('home')}<span>载入</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-test="${escapeHtml(host.id)}">${uiIcon('search')}<span>测试</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-shell="${escapeHtml(host.id)}" ${host.platform === 'windows' ? 'disabled title="Windows WebShell 需要单独验证 OpenSSH 管理通道"' : ''}>${uiIcon('terminal')}<span>WebShell</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-monitor="${escapeHtml(host.id)}">${uiIcon('chart')}<span>监控</span></button><button class="btn btn-secondary btn-sm icon-label" data-host-desktop="${escapeHtml(host.id)}">${uiIcon('server')}<span>远程桌面</span></button></div></div>
    </article>`).join('') : '<p class="host-list-empty">暂无保存主机。测试连接成功后，可在上方保存。</p>';
  container.querySelectorAll('[data-host-test]').forEach(button => button.addEventListener('click', () => { testSavedHost(button.dataset.hostTest).catch(() => {}); }));
  container.querySelectorAll('[data-host-load]').forEach(button => button.addEventListener('click', () => loadSavedHost(button.dataset.hostLoad)));
  container.querySelectorAll('[data-host-shell]').forEach(button => button.addEventListener('click', () => openSavedHostShell(button.dataset.hostShell)));
  container.querySelectorAll('[data-host-monitor]').forEach(button => button.addEventListener('click', () => openSavedHostMonitor(button.dataset.hostMonitor)));
  container.querySelectorAll('[data-host-desktop]').forEach(button => button.addEventListener('click', () => openSavedHostDesktop(button.dataset.hostDesktop)));
  if (typeof populateMonitorHosts === 'function') populateMonitorHosts();
}

async function loadSavedHost(id) {
  try {
    const cfg = await HostStore.config(id);
    $('#sshHost').value = cfg.host; $('#sshPort').value = cfg.port; $('#sshDesktopPort').value = cfg.desktopPort || 3389; $('#sshUser').value = cfg.username; $('#sshPlatform').value = cfg.platform || 'linux'; $('#sshEnvironment').value = cfg.environment || 'physical'; $('#sshMonitorBackend').value = cfg.monitorBackend || 'auto'; $('#sshPass').value = cfg.password; $('#sshPrivateKey').value = cfg.privateKey || ''; $('#sshHostName').value = cfg.name || ''; updatePlatformFields();
    AppState.activeHostId = id; AppState.connected = false; AppState.connectionTicket = ''; AppState.connectionTicketExpiresAt = 0; AppState.sshConfig = { host: '', port: 22, desktopPort: 3389, username: '', platform: 'linux', environment: 'physical', monitorBackend: 'auto', password: '', privateKey: '' };
    updateConnIndicator(false); updateUploadAvailability(); EventBus.emit('connection:changed', false); switchTab('connect'); showToast(`已载入 ${cfg.name || cfg.host}，请重新测试连接`, 'info');
  } catch (error) { showToast(error.message, 'error'); }
}

function testSavedHost(id, options = {}) {
  return HostConnectionGuard.run(id, () => executeSavedHostTest(id, options));
}

async function executeSavedHostTest(id, options = {}) {
  const status = [...document.querySelectorAll('[data-host-status]')].find(element => element.dataset.hostStatus === id);
  const button = [...document.querySelectorAll('[data-host-test]')].find(element => element.dataset.hostTest === id);
  if (button) button.disabled = true;
  try {
    const cfg = await HostStore.config(id);
    if (status) { status.className = 'host-status testing'; status.textContent = '正在测试…'; }
    const data = await http.post('/api/test-connection', cfg);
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
    const configs = await Promise.all(hosts.map(host => HostStore.config(host.id)));
    const data = await http.post('/api/test-connections', { hosts: configs });
    results = data.results || [];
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
    if (stored?.platform === 'windows') throw new Error('Windows WebShell 需要单独启用并验证 OpenSSH 管理通道；当前主机连接验证的是 RDP。');
    const cfg = await ensureSavedHostConnection(id);
    switchTab('terminal');
    requestAnimationFrame(() => connectShell(cfg));
  } catch (error) { showToast(error.message || 'WebShell 打开失败', 'error'); }
}

async function openSavedHostMonitor(id) {
  try { const cfg = await ensureSavedHostConnection(id); MonitorState.setConfig(id, cfg); switchTab('monitor'); loadMonitor(); } catch { /* 状态已由测试卡片显示 */ }
}

async function openSavedHostDesktop(id) {
  try {
    const cfg = await ensureSavedHostConnection(id);
    const protocol = cfg.platform === 'windows' ? 'rdp' : 'ssh';
    const desktopPort = cfg.platform === 'windows' ? (cfg.desktopPort || 3389) : 22;
    const data = await http.post('/api/remote-desktop/launch', { connectionTicket: AppState.connectionTicket, host: cfg.host, username: cfg.username, protocol, desktopPort });
    if (!data.url) throw new Error('远程桌面网关未返回地址');
    window.open(data.url, '_blank', 'noopener,noreferrer');
  } catch (error) { showToast(`远程桌面打开失败：${error.message}`, 'error'); }
}

function initHostList() { renderHostList(); $('#btnTestAllHosts')?.addEventListener('click', testAllSavedHosts); }
