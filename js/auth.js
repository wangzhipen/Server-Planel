/** 登录态管理，Token 仅保存在 sessionStorage。 */
async function loginPanel(username, password) {
  const data = await http.post('/api/auth/login', { username, password });
  AppState.token = data.token;
  AppState.username = data.username || username;
  AppState.isAuthenticated = true;
  sessionStorage.setItem(APP_CONFIG.auth.storageKey, data.token);
  $('#authOverlay').classList.remove('active');
  // Load authoritative server assets before rendering actionable host buttons.
  if (typeof HostStore !== 'undefined') {
    HostStore.migrateLegacy();
    try { await HostStore.refreshServer(); } catch (error) { console.warn('[HOSTS_REFRESH_AFTER_LOGIN]', error.message); }
  }
  EventBus.emit('auth:changed', true);
  if (typeof renderHostList === 'function') renderHostList();
  return data;
}

function clearAuthState() {
  AppState.authGeneration += 1;
  AppState.token = '';
  AppState.username = '';
  AppState.isAuthenticated = false;
  if (typeof TerminalTabs !== 'undefined') TerminalTabs.sessions.slice().forEach(session => TerminalTabs.close(session.id));
  if (typeof softwareState !== 'undefined') {
    if (softwareState.heartbeat) clearInterval(softwareState.heartbeat);
    if (softwareState.ws && softwareState.ws.readyState !== WebSocket.CLOSED && softwareState.ws.readyState !== WebSocket.CLOSING) softwareState.ws.close(1000, '登录态已失效');
    softwareState.ws = null;
    softwareState.heartbeat = null;
    softwareState.installing = false;
  }
  if (typeof stopMonitorPolling === 'function') stopMonitorPolling();
  if (typeof AgentStatusPolling !== 'undefined') AgentStatusPolling.stop();
  if (typeof resetMonitorUserState === 'function') resetMonitorUserState();
  if (typeof resetSoftwareUserState === 'function') resetSoftwareUserState();
  if (typeof TransferCenter !== 'undefined') TransferCenter.reset();
  AppState.connected = false;
  AppState.connectionTicket = '';
  AppState.connectionTicketExpiresAt = 0;
  AppState.stsCache = null;
  AppState.masterKey = null;
  AppState.activeHostId = '';
  AppState.sshConfig = { host: '', port: 22, username: '', platform: 'linux', environment: 'physical', monitorBackend: 'auto', password: '', privateKey: '' };
  AppState.files = [];
  sessionStorage.removeItem('panel_ai_api_keys');
  sessionStorage.removeItem('panel_ai_api_key');
  if (typeof resetAiUserState === 'function') resetAiUserState();
  if (AppState.activeUploads?.forEach) AppState.activeUploads.forEach(request => { try { request.abort?.(); } catch { /* ignore */ } });
  if (AppState.activeUploads?.clear) AppState.activeUploads.clear();
  ['sshHost', 'sshUser', 'sshPass', 'sshPrivateKey', 'sshHostName'].forEach(id => { const field = document.getElementById(id); if (field) field.value = ''; });
  const platform = document.getElementById('sshPlatform');
  if (platform) platform.value = 'linux';
  const environment = document.getElementById('sshEnvironment');
  if (environment) environment.value = 'physical';
  const monitorBackend = document.getElementById('sshMonitorBackend');
  if (monitorBackend) monitorBackend.value = 'auto';
  sessionStorage.removeItem(APP_CONFIG.auth.storageKey);
  const overlay = $('#authOverlay');
  if (overlay) overlay.classList.add('active');
  if (typeof renderHostList === 'function') renderHostList();
  EventBus.emit('auth:changed', false);
}

function initAuth() {
  AppState.token = sessionStorage.getItem(APP_CONFIG.auth.storageKey) || '';
  try {
    const payload = AppState.token.split('.')[1];
    const encoded = payload ? payload.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(payload.length / 4) * 4, '=') : '';
    AppState.username = encoded ? JSON.parse(atob(encoded)).username || '' : '';
  } catch { AppState.username = ''; }
  AppState.isAuthenticated = Boolean(AppState.token);
  if (typeof updateConnIndicator === 'function') updateConnIndicator(AppState.connected);
  if (!AppState.isAuthenticated) $('#authOverlay').classList.add('active');
  if (AppState.isAuthenticated) {
    // A restored JWT must hydrate the server host store as well; otherwise the
    // UI falls back to legacy localStorage entries with invalid server IDs.
    HostStore?.migrateLegacy?.();
    HostStore?.refreshServer?.().then(() => renderHostList?.()).catch(error => {
      console.warn('[HOSTS_REFRESH_AFTER_RESTORE]', error.message);
      renderHostList?.();
    });
  }
  $('#authForm').addEventListener('submit', async event => {
    event.preventDefault();
    try {
      await loginPanel($('#authUser').value.trim(), $('#authPassword').value);
      showToast('登录成功', 'success');
    } catch (error) { showToast(error.message, 'error'); }
  });
}

function changePanelPassword() {
  showModal({ title: '验证当前密码', message: '输入当前面板登录密码。', type: 'input', inputType: 'password', onConfirm: currentPassword => {
    if (!currentPassword) return showToast('请输入当前密码', 'error');
    showModal({ title: '设置新登录密码', message: '新密码至少 12 个字符。', type: 'input', inputType: 'password', onConfirm: async newPassword => {
      try {
        await http.post('/api/auth/change-password', { currentPassword, newPassword });
        showToast('登录密码已更新，请在下次登录时使用新密码', 'success');
      } catch (error) { showToast(error.message, 'error'); }
    } });
  } });
}
