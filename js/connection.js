/**
 * SSH 连接测试 & 配置管理
 */

function getSSHConfig() {
  return {
    host: $('#sshHost').value.trim(),
    port: parseInt($('#sshPort').value) || 22,
    username: $('#sshUser').value.trim(),
    password: $('#sshPass').value,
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
      AppState.activeHostId = saved.id;
      AppState.hosts = HostStore.list();
      renderHostList();
      showToast('主机已保存到主机列表', 'success');
    } catch (error) { showToast(error.message, 'error'); }
  };
  if (!cfg.password || AppState.masterKey) return persist('');
  showModal({ title: '设置面板主密码', message: '主密码仅保留在当前浏览器会话内，用于加密保存主机 SSH 密码。', type: 'input', inputType: 'password', onConfirm: persist });
}

function loadSSHConfig() {
  try {
    const raw = localStorage.getItem('ssh_config');
    if (!raw) return;
    const cfg = JSON.parse(raw);
    if (cfg.password) {
      localStorage.setItem('ssh_config', JSON.stringify({ host: cfg.host || '', port: cfg.port || 22, username: cfg.username || '', encryptedPassword: '' }));
      delete cfg.password;
    }
    if (cfg.host) $('#sshHost').value = cfg.host;
    if (cfg.port) $('#sshPort').value = cfg.port;
    if (cfg.username) $('#sshUser').value = cfg.username;
    if (cfg.name) $('#sshHostName').value = cfg.name;
    AppState.sshConfig = { host: cfg.host || '', port: cfg.port || 22, username: cfg.username || '', password: '' };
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
    const data = await http.post('/api/test-connection', cfg);

    if (data.success) {
      resultEl.className = 'conn-result success';
      resultEl.textContent = '✅ ' + data.message;
      AppState.connected = true;
      AppState.sshConfig = cfg;
      const savedHost = HostStore.list().find(item => item.host === cfg.host && item.port === cfg.port && item.username === cfg.username);
      AppState.activeHostId = savedHost?.id || '';
      if (savedHost) { HostStore.markConnected(savedHost.id); renderHostList(); }
      EventBus.emit('connection:changed', true);
      updateConnIndicator(true);
      updateUploadAvailability();
      showToast('连接成功！', 'success');
    } else {
      resultEl.className = 'conn-result error';
      resultEl.textContent = '❌ ' + data.message;
      AppState.connected = false;
      updateConnIndicator(false);
      EventBus.emit('connection:changed', false);
      updateUploadAvailability();
      showToast('连接失败', 'error');
    }
  } catch (err) {
    resultEl.className = 'conn-result error';
    resultEl.textContent = '❌ 请求失败: ' + err.message;
    AppState.connected = false;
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
  return ['host', 'port', 'username', 'password'].every(key => current[key] === AppState.sshConfig[key]);
}

function invalidateSSHConnection() {
  if (!AppState.connected || isCurrentSSHConnectionVerified()) return;
  AppState.connected = false;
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
