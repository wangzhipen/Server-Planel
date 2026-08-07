/** 服务器实时监控面板。 */
let monitorTimer = null;
async function loadMonitor() {
  try {
    const cfg = AppState.sshConfig;
    const data = await http.post('/api/server-stats', cfg);
    const cards = [['CPU', data.cpu], ['内存', data.memory], ['磁盘', data.disk], ['运行时间', data.uptime], ['进程数', data.processes]];
    $('#monitorGrid').innerHTML = cards.map(([label, value]) => `<div class="monitor-card"><span>${escapeHtml(label)}</span><strong>${escapeHtml(String(value || '-'))}</strong></div>`).join('');
  } catch (error) { showToast(error.message, 'error'); }
}
function initMonitor() { EventBus.on('tab:changed', tab => { clearInterval(monitorTimer); if (tab === 'monitor') { loadMonitor(); monitorTimer = setInterval(loadMonitor, APP_CONFIG.monitor.refreshInterval); } }); }
