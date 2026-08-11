/**
 * 登录后的管理后台：复用认证、审计和主机状态，不保存额外敏感信息。
 */
const AdminConsoleState = { data: null, loading: false };

function adminFormatDuration(seconds) {
  const total = Math.max(0, Math.floor(Number(seconds) || 0));
  const days = Math.floor(total / 86400); const hours = Math.floor((total % 86400) / 3600); const minutes = Math.floor((total % 3600) / 60);
  if (days) return `${days} 天 ${hours} 小时`;
  if (hours) return `${hours} 小时 ${minutes} 分钟`;
  return `${minutes} 分钟`;
}

function adminSessionExpiresAt(token = AppState.token) {
  try {
    const payload = String(token || '').split('.')[1] || '';
    const normalized = payload.replace(/-/g, '+').replace(/_/g, '/').padEnd(Math.ceil(payload.length / 4) * 4, '=');
    const exp = Number(JSON.parse(atob(normalized)).exp);
    return Number.isFinite(exp) ? exp * 1000 : 0;
  } catch { return 0; }
}

function adminSessionLabel(token = AppState.token, now = Date.now()) {
  const expiresAt = adminSessionExpiresAt(token);
  if (!expiresAt) return '当前会话';
  const remaining = expiresAt - now;
  if (remaining <= 0) return '即将失效';
  return `剩余 ${adminFormatDuration(remaining / 1000)}`;
}

function adminMetric(label, value, note, tone = '') {
  return `<article class="admin-metric ${tone}"><span>${escapeHtml(label)}</span><strong>${escapeHtml(value)}</strong><small>${escapeHtml(note)}</small></article>`;
}

function renderAdminReadiness(readiness) {
  const container = $('#adminReadiness');
  if (!container) return;
  if (!AppState.isAuthenticated) { container.innerHTML = ''; container.hidden = true; return; }
  container.hidden = false;
  if (!readiness) { container.innerHTML = '<div class="admin-empty"><strong>正在检查生产配置</strong><span>正在读取服务端安全和持久化状态。</span></div>'; return; }
  const labels = { ready: '可部署', attention: '建议优化', blocked: '存在阻塞' };
  const checks = (readiness.checks || []).map(item => {
    const iconName = item.status === 'pass' ? 'check' : item.status === 'warning' ? 'alert' : 'close';
    return `<article class="readiness-check ${escapeHtml(item.status)}">${uiIcon(iconName)}<div><strong>${escapeHtml(item.label)}</strong><small>${escapeHtml(item.message)}</small></div></article>`;
  }).join('');
  container.innerHTML = `<div class="admin-readiness-heading"><h3>${uiIcon('shield')}生产就绪检查</h3><span class="readiness-badge ${escapeHtml(readiness.status)}">${escapeHtml(labels[readiness.status] || '需要检查')}</span></div><div class="admin-readiness-grid">${checks}</div>`;
}

function renderAdminConsole(data = AdminConsoleState.data) {
  const container = $('#adminOverview');
  if (!container) return;
  if (!AppState.isAuthenticated) {
    container.innerHTML = '<div class="admin-empty"><strong>登录后可查看管理后台</strong><span>账户、安全状态和最近操作摘要会显示在这里。</span></div>';
    renderAdminReadiness(null);
    return;
  }
  if (!data) {
    container.innerHTML = '<div class="admin-loading"><span class="skeleton skeleton-line"></span><span class="skeleton skeleton-line"></span><span class="skeleton skeleton-line"></span></div>';
    renderAdminReadiness(null);
    return;
  }
  const hostCount = typeof HostStore !== 'undefined' ? HostStore.list().length : 0;
  const terminalCount = typeof TerminalTabs !== 'undefined' ? TerminalTabs.sessions.length : 0;
  const activeHost = AppState.connected ? (AppState.sshConfig.name || AppState.sshConfig.host || '当前主机') : '未连接';
  const failed = Number(data.audit?.failedCount) || 0;
  const passwordState = data.account?.passwordChangeEnabled ? '可在面板内修改' : '由部署环境管理';
  container.innerHTML = [
    adminMetric('当前账户', data.account?.username || AppState.username || '-', passwordState),
    adminMetric('登录会话', adminSessionLabel(), '会话到期后需重新登录'),
    adminMetric('已保存主机', String(hostCount), AppState.connected ? `已连接：${activeHost}` : '尚未连接主机'),
    adminMetric('终端会话', String(terminalCount), terminalCount ? '可在终端页继续操作' : '当前没有打开的终端'),
    adminMetric('审计记录', String(Number(data.audit?.total) || 0), `成功 ${Number(data.audit?.successCount) || 0} · 失败 ${failed}`, failed ? 'warning' : ''),
    adminMetric('面板运行', adminFormatDuration(data.panel?.uptimeSeconds), `版本 ${data.panel?.version || '-'}`),
  ].join('');
  renderAdminReadiness(data.readiness);
  const time = $('#adminRefreshTime');
  if (time) time.textContent = `服务端更新于 ${formatTime(data.panel?.serverTime)}`;
}

function resetAdminConsole() {
  AdminConsoleState.data = null;
  AdminConsoleState.loading = false;
  renderAdminConsole();
}

async function loadAdminConsole() {
  if (!AppState.isAuthenticated || AdminConsoleState.loading) return;
  const requestGeneration = AppState.authGeneration;
  AdminConsoleState.loading = true;
  const refresh = $('#btnRefreshAdmin');
  if (refresh) refresh.disabled = true;
  try {
    const data = await http.get('/api/admin/overview');
    if (!AppState.isAuthenticated || requestGeneration !== AppState.authGeneration) return;
    AdminConsoleState.data = data;
    renderAdminConsole(data);
  } catch (error) {
    if (AppState.isAuthenticated && requestGeneration === AppState.authGeneration) showToast(`管理后台加载失败：${error.message}`, 'error');
  } finally {
    if (requestGeneration === AppState.authGeneration) {
      AdminConsoleState.loading = false;
      if (refresh) refresh.disabled = false;
    }
  }
}

function initAdminConsole() {
  $('#btnRefreshAdmin')?.addEventListener('click', loadAdminConsole);
  $('#btnAdminPassword')?.addEventListener('click', changePanelPassword);
  $('#btnAdminLogs')?.addEventListener('click', () => switchTab('logs'));
  $('#btnAdminSettings')?.addEventListener('click', () => switchTab('settings'));
  $('#btnAdminLogout')?.addEventListener('click', () => showModal({ title: '退出登录', message: '退出后将关闭终端和安装会话，并清理本次浏览器会话中的敏感信息。', type: 'danger', onConfirm: clearAuthState }));
  EventBus.on('tab:changed', tab => { if (tab === 'admin') loadAdminConsole(); });
  EventBus.on('auth:changed', authenticated => { if (authenticated) loadAdminConsole(); else resetAdminConsole(); });
  renderAdminConsole();
}
