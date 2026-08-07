/** 审计日志列表。 */
async function loadLogs() {
  const type = $('#logType').value.trim();
  const result = $('#logResult').value;
  try {
    const params = new URLSearchParams(); if (type) params.set('type', type); if (result) params.set('result', result);
    const data = await http.get(`/api/logs${params.toString() ? `?${params}` : ''}`);
    const rows = data.logs || [];
    AppState.visibleLogs = rows;
    const success = rows.filter(row => row.result === 'success').length;
    $('#logSummary').textContent = `共 ${rows.length} 条 · 成功 ${success} · 失败 ${rows.length - success}`;
    $('#logTable').innerHTML = rows.length ? `<table class="log-table"><thead><tr><th>时间</th><th>IP</th><th>操作</th><th>目标</th><th>结果</th></tr></thead><tbody>${rows.map(row => `<tr><td>${escapeHtml(formatTime(row.time))}</td><td>${escapeHtml(row.ip)}</td><td><span class="log-type">${escapeHtml(row.type)}</span></td><td title="${escapeHtml(row.target)}">${escapeHtml(row.target || '-')}</td><td><span class="log-result ${row.result === 'success' ? 'success' : 'failed'}">${row.result === 'success' ? '成功' : '失败'}</span></td></tr>`).join('')}</tbody></table>` : '<p class="empty-hint">暂无匹配日志</p>';
  } catch (error) { showToast(error.message, 'error'); }
}
function exportVisibleLogs() {
  const rows = AppState.visibleLogs || [];
  if (!rows.length) return showToast('没有可导出的日志', 'info');
  const csv = ['时间,IP,操作,目标,结果', ...rows.map(row => [row.time, row.ip, row.type, row.target, row.result].map(value => `"${String(value || '').replace(/"/g, '""')}"`).join(','))].join('\n');
  const link = document.createElement('a'); link.href = URL.createObjectURL(new Blob([`\ufeff${csv}`], { type: 'text/csv;charset=utf-8' })); link.download = `panel-logs-${new Date().toISOString().slice(0, 10)}.csv`; link.click(); URL.revokeObjectURL(link.href);
}
function initLogger() { $('#btnLoadLogs').addEventListener('click', loadLogs); $('#btnExportLogs').addEventListener('click', exportVisibleLogs); $('#btnResetLogFilters').addEventListener('click', () => { $('#logType').value = ''; $('#logResult').value = ''; loadLogs(); }); $('#logType').addEventListener('keydown', e => { if (e.key === 'Enter') loadLogs(); }); $('#logResult').addEventListener('change', loadLogs); EventBus.on('tab:changed', tab => { if (tab === 'logs') loadLogs(); }); }
