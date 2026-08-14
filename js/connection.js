/**
 * SSH 连接测试 & 配置管理
 */

function getSSHConfig() {
  const host = $('#sshHost').value.trim();
  const port = parseInt($('#sshPort').value) || 22;
  const username = $('#sshUser').value.trim();
  const active = AppState.sshConfig || {};
  const privateKey = $('#sshPrivateKey')?.value || (active.host === host && Number(active.port || 22) === port && active.username === username ? (active.privateKey || '') : '');
  return {
    host, port, username, connectionMode: currentConnectionMode(),
    platform: $('#sshPlatform')?.value || active.platform || 'linux',
    environment: $('#sshEnvironment')?.value || active.environment || 'physical',
    monitorBackend: $('#sshMonitorBackend')?.value || active.monitorBackend || 'auto',
    desktopPort: parseInt($('#sshDesktopPort')?.value, 10) || active.desktopPort || 3389,
    password: $('#sshPass').value,
    privateKey,
    remoteUsername: $('#agentRemoteUser')?.value.trim() || '',
    remotePassword: $('#agentRemotePassword')?.value || '',
  };
}

function currentConnectionMode() {
  if (AppState.connectionMode === 'agent' || AppState.connectionMode === 'direct') return AppState.connectionMode;
  return document.querySelector('[data-connection-mode].active')?.dataset.connectionMode || 'direct';
}

const ConnectionTestState = { generation: 0, begin() { this.generation += 1; return this.generation; }, cancel() { this.generation += 1; }, current(value) { return value === this.generation; } };

const AgentStatusPolling = {
  timer: null, hostId: '', generation: 0,
  stop() { this.generation += 1; if (this.timer) clearTimeout(this.timer); this.timer = null; this.hostId = ''; },
  start(hostId) {
    const nextHostId = String(hostId || '');
    if (!nextHostId) return this.stop();
    if (this.hostId === nextHostId) return;
    this.stop(); this.hostId = nextHostId; const generation = this.generation;
    const poll = async () => {
      if (generation !== this.generation || !AppState.isAuthenticated || currentConnectionMode() !== 'agent' || PanelRouter?.current?.()?.route !== 'connect') return;
      if (document.hidden) { this.timer = setTimeout(poll, 15000); return; }
      try {
        const data = await http.get(`/api/hosts/${encodeURIComponent(this.hostId)}/agent/status`);
        if (generation !== this.generation || this.hostId !== String(data.hostId || '')) return;
        const current = HostStore.list().find(item => item.id === this.hostId) || {};
        renderAgentStatus({ ...current, ...(data.agent || {}), latestMetrics: data.metrics || null, latestDisks: data.disks || [] });
        if (data.agent?.connectionStatus === 'online' && data.agent?.channelOnline) { AppState.connected = true; updateConnIndicator(true); }
      } catch (error) { if (error?.status !== 401) console.warn('[AGENT_STATUS_POLL_FAILED]', error.message); }
      if (generation === this.generation) this.timer = setTimeout(poll, 5000);
    };
    poll();
  },
};
window.AgentStatusPolling = AgentStatusPolling;

function clearAgentRegistrationSecret() {
  const token = $('#agentRegistrationToken'); const command = $('#agentInstallCommandBox');
  if (token) { token.hidden = true; const code = token.querySelector('code'); if (code) code.textContent = ''; }
  if (command) command.hidden = true;
  if ($('#agentInstallCommand')) $('#agentInstallCommand').textContent = '';
}

function updateConnectionMode(mode = currentConnectionMode()) {
  const connectionMode = mode === 'agent' ? 'agent' : 'direct';
  if (false && connectionMode === 'agent' && $('#sshPlatform')?.value === 'windows') {
    AppState.connectionMode = 'direct';
    document.querySelectorAll('[data-connection-mode]').forEach(button => button.classList.toggle('active', button.dataset.connectionMode === 'direct'));
    showToast('当前 Agent runtime 仅支持 Linux；Windows 主机请使用直接连接并配置 OpenSSH/RDP', 'info');
    return updateConnectionMode('direct');
  }
  ConnectionTestState.cancel();
  const result = $('#connResult');
  if (result) { result.style.display = 'none'; result.className = 'conn-result'; result.textContent = ''; }
  if ($('#btnTestConn')) $('#btnTestConn').disabled = false;
  clearAgentRegistrationSecret();
  AppState.connectionMode = connectionMode;
  document.querySelectorAll('[data-connection-mode]').forEach(button => button.classList.toggle('active', button.dataset.connectionMode === connectionMode));
  document.querySelectorAll('.direct-connection-field').forEach(field => field.toggleAttribute('hidden', connectionMode === 'agent'));
  $('#sshDesktopPortField')?.toggleAttribute('hidden', connectionMode === 'agent' || $('#sshPlatform')?.value !== 'windows');
  $('#agentConnectionInfo')?.toggleAttribute('hidden', connectionMode !== 'agent');
  $('#btnUnlockSSH')?.toggleAttribute('hidden', connectionMode === 'agent');
  const hint = $('#connectionModeHint');
  if (hint) hint.textContent = connectionMode === 'agent'
    ? 'Agent 由目标服务器主动通过 HTTPS 连接面板，适用于异地、NAT、内网及无公网 IP 的服务器。保存主机后复制安装命令到目标 Linux 主机执行即可。'
    : 'Linux 主机测试验证 SSH；Windows 主机在远程桌面启用时验证 RDP。VMware/云虚拟机使用客体 IP 或 DNS 连接；远程 SFTP 与 WebShell 仅用于已验证 SSH 管理通道。';
  const testLabel = $('#btnTestConn span:last-child');
  const saveLabel = $('#btnSaveConn span:last-child');
  if (testLabel) testLabel.textContent = connectionMode === 'agent' ? '检查 Agent 状态' : '测试连接';
  if (saveLabel) saveLabel.textContent = connectionMode === 'agent' ? '保存并生成接入命令' : '保存到主机列表';
  if (connectionMode === 'agent') {
    $('#sshUser').value = 'agent'; $('#sshPass').value = ''; $('#sshPrivateKey').value = '';
    $('#agentConnectionStatus').textContent = 'Agent 将从目标主机主动连接面板';
    $('#agentConnectionDetail').textContent = '保存后生成一次性注册令牌；Agent 在线后，监控会自动写入当前主机。';
    const active = HostStore?.list?.().find(item => item.id === AppState.activeHostId);
    if ($('#agentRemoteUser') && active?.remoteCredential?.username) $('#agentRemoteUser').value = active.remoteCredential.username;
  } else AgentStatusPolling.stop();
}

function renderAgentRegistration(registration) {
  if (!registration?.registrationToken) return;
  const box = $('#agentRegistrationToken'); if (!box) return;
  box.hidden = false; box.querySelector('code').textContent = registration.registrationToken;
  $('#agentHostIdValue').textContent = registration.hostId || AppState.activeHostId || '--';
  $('#agentConnectionStatus').textContent = '等待 Agent 注册';
  $('#agentIdValue').textContent = '尚未注册';
  $('#agentConnectionDetail').textContent = `注册令牌将在 ${new Date(registration.registrationExpiresAt).toLocaleString()} 失效，仅可使用一次。`;
  $('#agentInstallCommand').textContent = registration.installCommand || '';
  $('#agentInstallCommandBox').hidden = false;
  $('#btnIssueAgentToken').hidden = false;
  AgentStatusPolling.start(registration.hostId || AppState.activeHostId);
}

async function ensureAgentRegistration(hostId, registration = null) {
  const resolved = registration?.registrationToken && registration?.installCommand
    ? registration
    : await http.post(`/api/hosts/${encodeURIComponent(hostId)}/agent/registration-token`, {});
  if (!resolved?.registrationToken || !resolved?.installCommand) throw new Error('Agent 接入命令生成失败，请重新生成一次性 Token');
  renderAgentRegistration(resolved);
  $('#agentInstallCommandBox')?.scrollIntoView({ behavior: 'smooth', block: 'center' });
  return resolved;
}

function agentPercent(value) { const number = Number(value); return Number.isFinite(number) ? `${number.toFixed(1)}%` : '等待采样'; }
function agentBytes(value) { const number = Number(value); if (!Number.isFinite(number)) return '等待采样'; if (number < 1024) return `${number.toFixed(0)} B/s`; if (number < 1024 ** 2) return `${(number / 1024).toFixed(1)} KB/s`; return `${(number / 1024 ** 2).toFixed(1)} MB/s`; }
function agentUptime(value) { const seconds = Number(value); if (!Number.isFinite(seconds)) return '等待采样'; const days = Math.floor(seconds / 86400); const hours = Math.floor((seconds % 86400) / 3600); return days ? `${days}天 ${hours}小时` : `${hours}小时`; }

function renderAgentStatus(host = {}) {
  const identity = host.agentIdentity || host.identity || {};
  const registered = Boolean(host.agentRegistered || host.lastHeartbeat);
  if (registered) clearAgentRegistrationSecret();
  $('#agentHostIdValue').textContent = host.id || host.hostId || AppState.activeHostId || '--';
  $('#agentIdValue').textContent = registered ? (host.agentId || '--') : '尚未注册';
  $('#agentVersion').textContent = host.agentVersion || '--';
  $('#agentLastHeartbeat').textContent = host.lastHeartbeat ? formatTime(host.lastHeartbeat) : '--';
  $('#agentIdentity').textContent = [identity.hostname, identity.ipAddress].filter(Boolean).join(' / ') || host.host || '--';
  const metrics = host.latestMetrics || null; const disk = host.latestDisks?.[0] || null;
  $('#agentMetricsStatus').textContent = metrics ? '正常' : '等待 Agent 首次上报';
  $('#agentConnectionStatus').textContent = host.channelOnline ? '在线 · 运维通道就绪' : host.connectionStatus === 'online' ? '监控在线 · 运维通道待升级' : registered ? '离线' : host.id || host.hostId || host.agentId ? '等待注册' : '等待创建';
  $('#agentMetricCpu').textContent = agentPercent(metrics?.cpuPercent);
  $('#agentMetricMemory').textContent = agentPercent(metrics?.memoryPercent);
  $('#agentMetricDisk').textContent = agentPercent(disk?.usagePercent);
  $('#agentMetricNetwork').textContent = metrics ? `入 ${agentBytes(metrics.networkRxBytesPerSec)} / 出 ${agentBytes(metrics.networkTxBytesPerSec)}` : '等待采样';
  $('#agentMetricUptime').textContent = agentUptime(metrics?.uptimeSeconds);
  const tokenBox = $('#agentRegistrationToken'); const commandBox = $('#agentInstallCommandBox');
  if (!registered && host.registrationPending && tokenBox?.hidden !== false) {
    $('#agentConnectionDetail').textContent = '注册令牌已生成但不再显示。如果尚未完成 Agent 注册，请重新生成接入令牌。';
    $('#btnIssueAgentToken').hidden = false; if (commandBox) commandBox.hidden = true;
  }
  if (host.id || host.hostId) AgentStatusPolling.start(host.id || host.hostId);
}

async function copyAgentRegistrationToken() {
  const value = $('#agentRegistrationToken code')?.textContent || '';
  if (!value) return showToast('请先保存 Agent 主机以生成注册令牌', 'info');
  try { await navigator.clipboard.writeText(value); showToast('已复制一次性注册令牌', 'success'); } catch { showToast('浏览器无法复制令牌，请手动复制', 'error'); }
}
async function copyAgentInstallCommand() {
  const value = $('#agentInstallCommand')?.textContent || '';
  if (!value) return showToast('请先保存 Agent 主机以生成安装命令', 'info');
  try { await navigator.clipboard.writeText(value); showToast('已复制 Agent 安装命令', 'success'); } catch { showToast('浏览器无法复制，请手动复制', 'error'); }
}
async function issueAgentRegistrationToken() {
  const hostId = AppState.activeHostId;
  if (!hostId) return showToast('请先保存 Agent 主机', 'info');
  try { renderAgentRegistration(await http.post(`/api/hosts/${encodeURIComponent(hostId)}/agent/registration-token`, {})); showToast('已生成新的一次性 Token', 'success'); }
  catch (error) { showToast(error.message, 'error'); }
}
window.renderAgentRegistration = renderAgentRegistration;
window.renderAgentStatus = renderAgentStatus;

async function saveSSHConfig() {
  const cfg = getSSHConfig();
  if (!cfg.host || (cfg.connectionMode === 'direct' && !cfg.username)) return showToast('请先填写主机地址和用户名', 'error');
  if (cfg.connectionMode === 'direct' && !isCurrentSSHConnectionVerified()) return showToast('请先测试连接成功，再保存到主机列表', 'error');
  const name = $('#sshHostName').value.trim() || `${cfg.username}@${cfg.host}`;
  const existing = HostModel.findEditableHost(HostStore.list(), AppState.activeHostId, cfg);
  const persist = async masterPassword => {
    try {
      if (masterPassword) await setMasterPassword(masterPassword);
      const saved = await HostStore.save({ ...cfg, name, id: existing?.id });
      HostStore.markConnected(saved.id);
      AppState.activeHostId = saved.id;
      HostContext?.setCurrentHost(saved.id, 'save');
      AppState.hosts = HostStore.list();
      renderHostList();
      if (cfg.connectionMode === 'agent') {
        const current = HostStore.list().find(item => item.id === saved.id) || saved;
        renderAgentStatus(current);
        await ensureAgentRegistration(saved.id, saved.agentRegistration);
        showToast('Agent 接入命令已生成，请复制到目标服务器执行', 'success');
      } else showToast('主机已保存到主机列表', 'success');
      return saved;
    } catch (error) { showToast(error.message, 'error'); }
  };
  if (Array.isArray(HostStore.serverHosts)) return persist('');
  if ((!cfg.password && !cfg.privateKey) || AppState.masterKey) return persist('');
  showModal({ title: '设置面板主密码', message: '主密码仅保留在当前浏览器会话内，用于加密保存主机 SSH 密码。', type: 'input', inputType: 'password', onConfirm: persist });
}

function loadSSHConfig() {
  try {
    const raw = localStorage.getItem('ssh_config');
    if (!raw) return;
    const cfg = JSON.parse(raw);
    let migrated = false;
    if (cfg.password) { delete cfg.password; migrated = true; }
    if (cfg.privateKey) { delete cfg.privateKey; migrated = true; }
    if (migrated) localStorage.setItem('ssh_config', JSON.stringify({ host: cfg.host || '', port: cfg.port || 22, desktopPort: cfg.desktopPort || 3389, username: cfg.username || '', platform: cfg.platform || 'linux', environment: cfg.environment || 'physical', monitorBackend: cfg.monitorBackend || 'auto', encryptedPassword: '', encryptedPrivateKey: '' }));
    if (cfg.host) $('#sshHost').value = cfg.host;
    if (cfg.port) $('#sshPort').value = cfg.port;
    if (cfg.username) $('#sshUser').value = cfg.username;
    if (cfg.platform) $('#sshPlatform').value = cfg.platform;
    if (cfg.environment) $('#sshEnvironment').value = cfg.environment;
    if (cfg.monitorBackend) $('#sshMonitorBackend').value = cfg.monitorBackend;
    if (cfg.desktopPort) $('#sshDesktopPort').value = cfg.desktopPort;
    if (cfg.name) $('#sshHostName').value = cfg.name;
    AppState.sshConfig = { host: cfg.host || '', port: cfg.port || 22, desktopPort: cfg.desktopPort || 3389, username: cfg.username || '', platform: cfg.platform || 'linux', environment: cfg.environment || 'physical', monitorBackend: cfg.monitorBackend || 'auto', password: '', privateKey: '' };
    updatePlatformFields();
  } catch (e) {
    console.warn('读取SSH配置失败', e);
  }
}

async function testConnection() {
  const cfg = getSSHConfig();
  const resultEl = $('#connResult');
  const testButton = $('#btnTestConn');
  const generation = ConnectionTestState.begin();

  if (!cfg.host || (cfg.connectionMode === 'direct' && !cfg.username)) {
    showToast('请填写主机地址和用户名', 'error');
    return;
  }

  resultEl.style.display = 'block';
  resultEl.className = 'conn-result testing';
  resultEl.textContent = '⏳ 正在测试连接...';
  testButton.disabled = true;

  try {
    if (cfg.connectionMode === 'agent') {
      const existingAgent = HostModel.findEditableHost(HostStore.list(), AppState.activeHostId, cfg);
      if (!existingAgent) {
        const saved = await saveSSHConfig();
        if (!saved) throw new Error('Agent 主机保存失败，请重试');
        resultEl.className = 'conn-result success';
        resultEl.textContent = 'Agent 主机已创建，请复制安装命令到内网服务器执行。Agent 注册并上报心跳后将自动显示在线。';
        return;
      }
      const data = await http.post(`/api/hosts/${encodeURIComponent(existingAgent.id)}/test`, {});
      if (!ConnectionTestState.current(generation)) return;
      if (!data.success) throw new Error(data.message);
      resultEl.className = 'conn-result success';
      resultEl.textContent = data.message || 'Agent 在线，监控正常';
      await HostStore.refreshServer(); renderAgentStatus(HostStore.list().find(item => item.id === existingAgent.id) || existingAgent);
      if (!ConnectionTestState.current(generation)) return;
      AppState.activeHostId = existingAgent.id; AppState.connected = true; AppState.connectionTicket = ''; AppState.connectionTicketExpiresAt = 0; AgentStatusPolling.start(existingAgent.id);
      updateConnIndicator(true); EventBus.emit('connection:changed', true); renderHostList(); return;
    }
    const name = $('#sshHostName').value.trim() || `${cfg.username}@${cfg.host}`;
    const existing = HostModel.findEditableHost(HostStore.list(), AppState.activeHostId, cfg);
    const data = existing
      ? await http.post(`/api/hosts/${encodeURIComponent(existing.id)}/test`, {})
      : await http.post('/api/hosts/test-connection', { address: cfg.host, port: cfg.port, username: cfg.username, password: cfg.password, privateKey: cfg.privateKey, os: cfg.platform });
    if (!ConnectionTestState.current(generation)) return;

    if (data.success) {
      resultEl.className = 'conn-result success';
      resultEl.textContent = '✅ ' + data.message;
      AppState.connected = true;
      AppState.sshConfig = { ...cfg };
      AppState.connectionTicket = data.connectionTicket || '';
      AppState.connectionTicketExpiresAt = Number(data.connectionTicketExpiresAt) || 0;
      AppState.activeHostId = existing?.id || '';
      EventBus.emit('connection:changed', true);
      updateConnIndicator(true);
      updateUploadAvailability();
      showToast('连接成功！', 'success');
    } else {
      resultEl.className = 'conn-result error';
      resultEl.textContent = '❌ ' + data.message;
      AppState.connected = false;
      AppState.connectionTicket = '';
      AppState.connectionTicketExpiresAt = 0;
      updateConnIndicator(false);
      EventBus.emit('connection:changed', false);
      updateUploadAvailability();
      showToast('连接失败', 'error');
    }
  } catch (err) {
    if (!ConnectionTestState.current(generation)) return;
    resultEl.className = 'conn-result error';
    resultEl.textContent = '❌ 请求失败: ' + err.message;
    AppState.connected = false;
    AppState.connectionTicket = '';
    AppState.connectionTicketExpiresAt = 0;
    updateConnIndicator(false);
    EventBus.emit('connection:changed', false);
    updateUploadAvailability();
    showToast('网络错误', 'error');
  } finally {
    if (ConnectionTestState.current(generation)) testButton.disabled = false;
  }
}

function updateConnIndicator(connected) {
  const el = $('#connIndicator');
  if (connected) {
    el.className = 'conn-indicator connected';
    el.innerHTML = '<span class="dot"></span> 已登录 · 已连接主机';
  } else {
    const authenticated = Boolean(AppState.isAuthenticated);
    el.className = `conn-indicator ${authenticated ? 'authenticated' : ''}`.trim();
    el.innerHTML = `<span class="dot"></span> ${authenticated ? '已登录 · 未连接主机' : '未登录'}`;
  }
}

function isCurrentSSHConnectionVerified() {
  if (currentConnectionMode() === 'agent') return AppState.connected;
  if (!AppState.connected) return false;
  const current = getSSHConfig();
  return ['host', 'port', 'desktopPort', 'username', 'platform', 'environment', 'monitorBackend', 'password', 'privateKey'].every(key => current[key] === (AppState.sshConfig[key] || (key === 'platform' ? 'linux' : key === 'environment' ? 'physical' : key === 'monitorBackend' ? 'auto' : key === 'desktopPort' ? 3389 : '')));
}

function invalidateSSHConnection() {
  if (!AppState.connected || isCurrentSSHConnectionVerified()) return;
  AppState.connected = false;
  AppState.connectionTicket = '';
  AppState.connectionTicketExpiresAt = 0;
  updateConnIndicator(false);
  EventBus.emit('connection:changed', false);
  updateUploadAvailability();
}

function unlockSSHPassword() {
  showModal({ title: '解锁 SSH 密码', message: '输入面板主密码以恢复本次会话的 SSH 密码。', type: 'input', onConfirm: async password => {
    try {
      await setMasterPassword(password);
      const cfg = JSON.parse(localStorage.getItem('ssh_config') || '{}');
      $('#sshPass').value = await decryptField(cfg.encryptedPassword || '');
      AppState.sshConfig = getSSHConfig();
      showToast('SSH 密码已解锁', 'success');
    } catch { showToast('主密码错误或未保存加密密码', 'error'); }
  } });
}
