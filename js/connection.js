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
  };
}

function currentConnectionMode() { return document.querySelector('[data-connection-mode].active')?.dataset.connectionMode || 'direct'; }

function updateConnectionMode(mode = currentConnectionMode()) {
  const connectionMode = mode === 'agent' ? 'agent' : 'direct';
  AppState.connectionMode = connectionMode;
  document.querySelectorAll('[data-connection-mode]').forEach(button => button.classList.toggle('active', button.dataset.connectionMode === connectionMode));
  document.querySelectorAll('.direct-connection-field').forEach(field => field.toggleAttribute('hidden', connectionMode === 'agent'));
  $('#sshDesktopPortField')?.toggleAttribute('hidden', connectionMode === 'agent' || $('#sshPlatform')?.value !== 'windows');
  $('#agentConnectionInfo')?.toggleAttribute('hidden', connectionMode !== 'agent');
  $('#btnUnlockSSH')?.toggleAttribute('hidden', connectionMode === 'agent');
  const testLabel = $('#btnTestConn span:last-child');
  const saveLabel = $('#btnSaveConn span:last-child');
  if (testLabel) testLabel.textContent = connectionMode === 'agent' ? '检查 Agent 状态' : '测试连接';
  if (saveLabel) saveLabel.textContent = connectionMode === 'agent' ? '保存并生成接入命令' : '保存到主机列表';
  if (connectionMode === 'agent') {
    $('#sshUser').value = 'agent'; $('#sshPass').value = ''; $('#sshPrivateKey').value = '';
    $('#agentConnectionStatus').textContent = 'Agent 将从目标主机主动连接面板';
    $('#agentConnectionDetail').textContent = '保存后生成一次性注册令牌；Agent 在线后，监控会自动写入当前主机。';
  }
}

function renderAgentRegistration(registration) {
  if (!registration?.registrationToken) return;
  const box = $('#agentRegistrationToken'); if (!box) return;
  box.hidden = false; box.querySelector('code').textContent = registration.registrationToken;
  $('#agentConnectionStatus').textContent = '等待 Agent 注册';
  $('#agentIdValue').textContent = registration.agentId;
  $('#agentConnectionDetail').textContent = `注册令牌将在 ${new Date(registration.registrationExpiresAt).toLocaleString()} 失效，仅可使用一次。`;
  const panelUrl = location.origin;
  const command = `curl -fsSL ${panelUrl}/api/agents/install.sh | sudo bash -s -- --server ${panelUrl} --agent-id ${registration.agentId} --token ${registration.registrationToken}`;
  $('#agentInstallCommand').textContent = command;
  $('#agentInstallCommandBox').hidden = false;
  $('#btnIssueAgentToken').hidden = false;
}

function renderAgentStatus(host = {}) {
  const identity = host.agentIdentity || host.identity || {};
  $('#agentIdValue').textContent = host.agentId || '--';
  $('#agentVersion').textContent = host.agentVersion || '--';
  $('#agentLastHeartbeat').textContent = host.lastHeartbeat ? formatTime(host.lastHeartbeat) : '--';
  $('#agentIdentity').textContent = [identity.hostname, identity.ipAddress].filter(Boolean).join(' / ') || host.host || '--';
  $('#agentMetricsStatus').textContent = host.lastHeartbeat ? '已接收实时数据' : '等待采样';
  $('#agentConnectionStatus').textContent = host.connectionStatus === 'online' ? '在线' : host.agentId ? '待注册或离线' : '等待创建';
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
  const existing = HostStore.list().find(item => item.id === AppState.activeHostId || (item.host === cfg.host && item.port === cfg.port && item.username === cfg.username));
  const persist = async masterPassword => {
    try {
      if (masterPassword) await setMasterPassword(masterPassword);
      const saved = await HostStore.save({ ...cfg, name, id: existing?.id });
      HostStore.markConnected(saved.id);
      AppState.activeHostId = saved.id;
      AppState.hosts = HostStore.list();
      renderHostList();
      if (cfg.connectionMode === 'agent') {
        const current = HostStore.list().find(item => item.id === saved.id) || saved;
        renderAgentStatus(current);
        showToast('Agent 主机已保存，请在目标主机执行安装命令', 'success');
      } else showToast('主机已保存到主机列表', 'success');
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

  if (!cfg.host || (cfg.connectionMode === 'direct' && !cfg.username)) {
    showToast('请填写主机地址和用户名', 'error');
    return;
  }

  resultEl.style.display = 'block';
  resultEl.className = 'conn-result testing';
  resultEl.textContent = '⏳ 正在测试连接...';

  try {
    if (cfg.connectionMode === 'agent') {
      const existingAgent = HostStore.list().find(item => item.id === AppState.activeHostId && item.connectionMode === 'agent');
      if (!existingAgent) { await saveSSHConfig(); return; }
      const data = await http.post(`/api/hosts/${encodeURIComponent(existingAgent.id)}/test`, {});
      if (!data.success) throw new Error(data.message);
      resultEl.className = 'conn-result success';
      resultEl.textContent = data.message || 'Agent 在线，监控正常';
      await HostStore.refreshServer(); renderAgentStatus(HostStore.list().find(item => item.id === existingAgent.id) || existingAgent);
      AppState.activeHostId = existingAgent.id; AppState.connected = true; AppState.connectionTicket = ''; AppState.connectionTicketExpiresAt = 0;
      updateConnIndicator(true); EventBus.emit('connection:changed', true); renderHostList(); return;
    }
    const name = $('#sshHostName').value.trim() || `${cfg.username}@${cfg.host}`;
    const existing = HostStore.list().find(item => item.id === AppState.activeHostId || (item.host === cfg.host && item.port === cfg.port && item.username === cfg.username));
    const data = existing
      ? await http.post(`/api/hosts/${encodeURIComponent(existing.id)}/test`, {})
      : await http.post('/api/hosts/test-connection', { address: cfg.host, port: cfg.port, username: cfg.username, password: cfg.password, privateKey: cfg.privateKey, os: cfg.platform });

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
    resultEl.className = 'conn-result error';
    resultEl.textContent = '❌ 请求失败: ' + err.message;
    AppState.connected = false;
    AppState.connectionTicket = '';
    AppState.connectionTicketExpiresAt = 0;
    updateConnIndicator(false);
    EventBus.emit('connection:changed', false);
    updateUploadAvailability();
    showToast('网络错误', 'error');
  }
}

function updateConnIndicator(connected) {
  const el = $('#connIndicator');
  if (connected) {
    el.className = 'conn-indicator connected';
    el.innerHTML = '<span class="dot"></span> 已连接';
  } else {
    el.className = 'conn-indicator';
    el.innerHTML = '<span class="dot"></span> 未连接';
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
