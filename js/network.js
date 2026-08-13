/** Browser connectivity, readiness and authentication state probe. */
const NetworkState = Object.freeze({ OFFLINE: 'offline', BACKEND_ONLINE: 'backend-online', BACKEND_NOT_READY: 'backend-not-ready', AUTHENTICATED: 'authenticated', AUTH_EXPIRED: 'auth-expired' });

function setNetworkState(next) {
  if (AppState.networkState === next) return;
  AppState.networkState = next;
  const usable = next === NetworkState.AUTHENTICATED;
  // Authentication is intentionally separate from backend reachability.  A
  // login form must remain interactive while the backend is online but the
  // visitor has not authenticated yet (or their token has expired).
  const disablePanelActions = next === NetworkState.OFFLINE || next === NetworkState.BACKEND_NOT_READY;
  AppState.isOnline = next !== NetworkState.OFFLINE;
  document.body.classList.toggle('is-offline', disablePanelActions);
  const banner = $('#networkBanner');
  const labels = { [NetworkState.OFFLINE]: '服务连接失败', [NetworkState.BACKEND_NOT_READY]: '服务暂未就绪', [NetworkState.AUTH_EXPIRED]: '登录状态已失效，请重新登录', [NetworkState.AUTHENTICATED]: '网络已恢复' };
  if (banner && labels[next]) { banner.textContent = labels[next]; banner.className = `network-banner ${usable ? 'recovered' : 'offline'}`; banner.hidden = false; if (usable) setTimeout(() => { if (AppState.networkState === next) banner.hidden = true; }, 2000); }
  EventBus.emit('network:changed', usable);
}

async function probeNetworkState() {
  try {
    const health = await fetch(getApiUrl('/api/health'), { cache: 'no-store' });
    if (!health.ok) return setNetworkState(NetworkState.OFFLINE);
    const ready = await fetch(getApiUrl('/api/ready'), { cache: 'no-store' });
    if (!ready.ok) return setNetworkState(NetworkState.BACKEND_NOT_READY);
    if (!AppState.token) return setNetworkState(NetworkState.BACKEND_ONLINE);
    const auth = await fetch(getApiUrl('/api/auth/me'), { headers: { Authorization: `Bearer ${AppState.token}` }, cache: 'no-store' });
    if (auth.status === 401) { clearAuthState(); return setNetworkState(NetworkState.AUTH_EXPIRED); }
    setNetworkState(auth.ok ? NetworkState.AUTHENTICATED : NetworkState.BACKEND_ONLINE);
  } catch { setNetworkState(NetworkState.OFFLINE); }
}

function initNetwork() {
  EventBus.on('network:changed', usable => {
    const selector = '#btnTestConn, #btnSaveConn, #btnUnlockSSH, #btnTestAllHosts, #btnUpload, #fileInput, #btnRefreshFiles, #btnDownloadSelected, #btnMoveSelected, #btnDeleteSelected, #btnConnectShell, #btnDisconnectShell, #btnRefreshMonitor, #btnRefreshAdmin, #btnLoadLogs, #btnExportLogs, [data-host-test], [data-host-shell], [data-host-monitor], [data-host-desktop], [data-action], [data-mode]';
    document.querySelectorAll(selector).forEach(element => { if (!usable && !element.disabled) { element.dataset.networkDisabled = 'true'; element.disabled = true; } if (usable && element.dataset.networkDisabled === 'true') { delete element.dataset.networkDisabled; element.disabled = false; } });
    if (usable) updateUploadAvailability?.();
  });
  window.addEventListener('online', probeNetworkState); window.addEventListener('offline', () => setNetworkState(NetworkState.OFFLINE));
  probeNetworkState(); setInterval(probeNetworkState, 30000);
}
