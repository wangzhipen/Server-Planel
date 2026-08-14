/** 登录态管理，Token 仅保存在 sessionStorage。 */
function getAuthHostStore() {
  return typeof HostStore !== 'undefined' ? HostStore : globalThis.HostStore;
}

function getAuthHostContext() {
  return typeof HostContext !== 'undefined' ? HostContext : globalThis.HostContext;
}

async function loginPanel(username, password) {
  AppState.authStatus = 'unknown';
  try {
    const data = await http.post('/api/auth/login', { username, password });
    AppState.token = data.token;
    sessionStorage.setItem(APP_CONFIG.auth.storageKey, data.token);
    const identity = await http.get('/api/auth/me');
    AppState.currentUser = { id: identity.id || '', username: identity.username || data.username || username, role: identity.role || data.role || 'member' };
    AppState.username = AppState.currentUser.username;
    AppState.isAuthenticated = true;
    AppState.authStatus = 'authenticated';
    $('#authOverlay').classList.remove('active');
    const hostStore = getAuthHostStore();
    const hostContext = getAuthHostContext();
    if (hostStore) {
      hostStore.migrateLegacy();
      hostContext?.setLoading?.(true);
      await hostStore.refreshServer();
      hostContext?.bootstrap?.();
    }
    EventBus.emit('auth:changed', true);
    if (typeof renderHostList === 'function') renderHostList();
    if (typeof initAuthenticatedApplication === 'function') await initAuthenticatedApplication();
    return data;
  } catch (error) {
    clearAuthState();
    throw error;
  }
}

function clearAuthState() {
  if (AppState.authStatus === 'unauthenticated' && !AppState.token) return false;
  AppState.authGeneration += 1;
  AppState.token = '';
  AppState.username = '';
  AppState.currentUser = null;
  AppState.authStatus = 'unauthenticated';
  AppState.isAuthenticated = false;
  getAuthHostStore()?.reset?.();
  getAuthHostContext()?.clear?.('logout');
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
  globalThis.AISecretStore?.clear?.();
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
  globalThis.PanelRouter?.navigate?.('connect', { force: true });
  return true;
}

async function initAuth() {
  AppState.token = sessionStorage.getItem(APP_CONFIG.auth.storageKey) || '';
  AppState.authStatus = 'unknown';
  AppState.isAuthenticated = false;
  if (typeof updateConnIndicator === 'function') updateConnIndicator(AppState.connected);
  $('#authForm').addEventListener('submit', async event => {
    event.preventDefault();
    try {
      await loginPanel($('#authUser').value.trim(), $('#authPassword').value);
      showToast('登录成功', 'success');
    } catch (error) { showToast(error.message, 'error'); }
  });
  if (!AppState.token) {
    AppState.authStatus = 'unauthenticated';
    $('#authOverlay').classList.add('active');
    return false;
  }
  try {
    const identity = await http.get('/api/auth/me');
    AppState.currentUser = { id: identity.id || '', username: identity.username || '', role: identity.role || 'member' };
    AppState.username = AppState.currentUser.username;
    AppState.isAuthenticated = true;
    AppState.authStatus = 'authenticated';
    const hostStore = getAuthHostStore();
    const hostContext = getAuthHostContext();
    hostStore?.migrateLegacy?.();
    hostContext?.setLoading?.(true);
    await hostStore?.refreshServer?.();
    hostContext?.bootstrap?.();
    $('#authOverlay').classList.remove('active');
    EventBus.emit('auth:changed', true);
    renderHostList?.();
    return true;
  } catch (error) {
    console.warn('[AUTH_BOOTSTRAP_FAILED]', error.message);
    clearAuthState();
    return false;
  }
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
