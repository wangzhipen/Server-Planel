/** 浏览器在线状态和服务健康检测。 */
function initNetwork() {
  const update = online => {
    AppState.isOnline = online;
    document.body.classList.toggle('is-offline', !online);
    const banner = $('#networkBanner');
    banner.textContent = online ? '✅ 网络已恢复' : '⚠️ 网络已断开，正在尝试重连...';
    banner.className = `network-banner ${online ? 'recovered' : 'offline'}`;
    banner.hidden = false;
    if (online) setTimeout(() => { banner.hidden = true; }, 2000);
    EventBus.emit('network:changed', online);
  };
  window.addEventListener('online', () => update(true));
  window.addEventListener('offline', () => update(false));
  setInterval(async () => { try { await fetch(getApiUrl('/api/health')); if (!AppState.isOnline) update(true); } catch { if (AppState.isOnline) update(false); } }, 30000);
}
