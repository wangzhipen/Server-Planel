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
    host, port, username,
    platform: $('#sshPlatform')?.value || active.platform || 'linux',
    environment: $('#sshEnvironment')?.value || active.environment || 'physical',
    monitorBackend: $('#sshMonitorBackend')?.value || active.monitorBackend || 'auto',
    desktopPort: parseInt($('#sshDesktopPort')?.value, 10) || active.desktopPort || 3389,
    password: $('#sshPass').value,
    privateKey,
  };
}

async function saveSSHConfig() {
  const cfg = getSSHConfig();
  if (!cfg.host || !cfg.username) return showToast('请先填写主机地址和用户名', 'error');
  if (!isCurrentSSHConnectionVerified()) return showToast('请先测试连接成功，再保存到主机列表', 'error');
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
      showToast('主机已保存到主机列表', 'success');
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

  if (!cfg.host || !cfg.username) {
    showToast('请填写主机地址和用户名', 'error');
    return;
  }

  resultEl.style.display = 'block';
  resultEl.className = 'conn-result testing';
  resultEl.textContent = '⏳ 正在测试连接...';

  try {
    const name = $('#sshHostName').value.trim() || `${cfg.username}@${cfg.host}`;
    const existing = HostStore.list().find(item => item.id === AppState.activeHostId || (item.host === cfg.host && item.port === cfg.port && item.username === cfg.username));
    const saved = await HostStore.save({ ...cfg, name, id: existing?.id });
    const data = await http.post(`/api/hosts/${encodeURIComponent(saved.id)}/test`, {});

    if (data.success) {
      const serverConfig = await HostStore.config(saved.id);
      $('#sshPass').value = '';
      $('#sshPrivateKey').value = '';
      resultEl.className = 'conn-result success';
      resultEl.textContent = '✅ ' + data.message;
      AppState.connected = true;
      AppState.sshConfig = serverConfig;
      AppState.connectionTicket = data.connectionTicket || '';
      AppState.connectionTicketExpiresAt = Number(data.connectionTicketExpiresAt) || 0;
      AppState.activeHostId = saved.id;
      HostStore.markConnected(saved.id);
      renderHostList();
      if (typeof MonitorState !== 'undefined') MonitorState.setConfig(saved.id, serverConfig);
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
