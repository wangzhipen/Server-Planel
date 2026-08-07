/** 服务器实时监控面板。 */
let monitorTimer = null;
let monitorCountdownTimer = null;
let monitorLoading = false;
function renderMonitorLoading() { $('#monitorGrid').innerHTML = Array.from({ length: 5 }, () => '<div class="monitor-card"><div class="skeleton skeleton-line"></div><div class="skeleton skeleton-line monitor-skeleton-value"></div></div>').join(''); }
async function loadMonitor() {
  if (monitorLoading || !AppState.isAuthenticated) return;
  monitorLoading = true;
  renderMonitorLoading();
  $('#monitorStatus').textContent = '正在更新...';
  try {
    const cfg = AppState.sshConfig;
    const data = await http.post('/api/server-stats', cfg);
    const cards = [
      ['CPU 使用率', data.cpuPercent, '%', 'cpu'],
      ['内存使用率', data.memoryPercent, '%', 'memory'],
      ['磁盘使用率', data.diskPercent, '%', 'disk'],
      ['运行时间', data.uptime, '', 'text'],
      ['进程数', data.processes, '', 'text'],
    ];
    $('#monitorGrid').innerHTML = cards.map(([label, value, unit, type]) => { const numeric = Number(value); const percent = Number.isFinite(numeric) && unit === '%' ? Math.max(0, Math.min(100, numeric)) : 0; return `<div class="monitor-card"><span>${escapeHtml(label)}</span><strong>${escapeHtml(String(value ?? '-'))}${unit}</strong>${type !== 'text' ? `<div class="metric-track"><i style="width:${percent}%"></i></div>` : ''}</div>`; }).join('');
    $('#monitorStatus').textContent = `更新于 ${new Date().toLocaleTimeString()} · ${Math.round(APP_CONFIG.monitor.refreshInterval / 1000)} 秒后自动刷新`;
  } catch (error) { $('#monitorStatus').textContent = '更新失败'; showToast(error.message, 'error'); }
  finally { monitorLoading = false; }
}
function initMonitor() { $('#btnRefreshMonitor').addEventListener('click', loadMonitor); EventBus.on('tab:changed', tab => { clearInterval(monitorTimer); clearInterval(monitorCountdownTimer); if (tab === 'monitor') { let seconds = Math.round(APP_CONFIG.monitor.refreshInterval / 1000); loadMonitor(); monitorTimer = setInterval(() => { seconds = Math.round(APP_CONFIG.monitor.refreshInterval / 1000); loadMonitor(); }, APP_CONFIG.monitor.refreshInterval); monitorCountdownTimer = setInterval(() => { if (!monitorLoading && seconds > 0) { seconds--; $('#monitorStatus').textContent = `更新于 ${new Date().toLocaleTimeString()} · ${seconds} 秒后自动刷新`; } }, 1000); } }); }
