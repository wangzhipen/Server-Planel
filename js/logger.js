/** 审计日志列表。 */
async function loadLogs() {
  const type = $('#logType').value.trim();
  const result = $('#logResult').value;
  try {
    const params = new URLSearchParams(); if (type) params.set('type', type); if (result) params.set('result', result);
    const data = await http.get(`/api/logs${params.toString() ? `?${params}` : ''}`);
    const rows = data.logs || [];
    const success = rows.filter(row => row.result === 'success').length;
    $('#logSummary').textContent = `共 ${rows.length} 条 · 成功 ${success} · 失败 ${rows.length - success}`;
    $('#logTable').innerHTML = rows.length ? `<table class="log-table"><thead><tr><th>时间</th><th>IP</th><th>操作</th><th>目标</th><th>结果</th></tr></thead><tbody>${rows.map(row => `<tr><td>${escapeHtml(formatTime(row.time))}</td><td>${escapeHtml(row.ip)}</td><td><span class="log-type">${escapeHtml(row.type)}</span></td><td title="${escapeHtml(row.target)}">${escapeHtml(row.target || '-')}</td><td><span class="log-result ${row.result === 'success' ? 'success' : 'failed'}">${row.result === 'success' ? '成功' : '失败'}</span></td></tr>`).join('')}</tbody></table>` : '<p class="empty-hint">暂无匹配日志</p>';
  } catch (error) { showToast(error.message, 'error'); }
}
function initLogger() { $('#btnLoadLogs').addEventListener('click', loadLogs); $('#logType').addEventListener('keydown', e => { if (e.key === 'Enter') loadLogs(); }); $('#logResult').addEventListener('change', loadLogs); EventBus.on('tab:changed', tab => { if (tab === 'logs') loadLogs(); }); }
