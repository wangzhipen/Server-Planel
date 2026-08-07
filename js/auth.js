/** 登录态管理，Token 仅保存在 sessionStorage。 */
async function loginPanel(username, password) {
  const data = await http.post('/api/auth/login', { username, password });
  AppState.token = data.token;
  AppState.isAuthenticated = true;
  sessionStorage.setItem(APP_CONFIG.auth.storageKey, data.token);
  $('#authOverlay').classList.remove('active');
  EventBus.emit('auth:changed', true);
  return data;
}

function clearAuthState() {
  AppState.token = '';
  AppState.isAuthenticated = false;
  sessionStorage.removeItem(APP_CONFIG.auth.storageKey);
  const overlay = $('#authOverlay');
  if (overlay) overlay.classList.add('active');
}

function initAuth() {
  AppState.token = sessionStorage.getItem(APP_CONFIG.auth.storageKey) || '';
  AppState.isAuthenticated = Boolean(AppState.token);
  if (!AppState.isAuthenticated) $('#authOverlay').classList.add('active');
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
