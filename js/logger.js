/** 操作审计日志列表与分页。 */
const logState = { page: 1, pageSize: 20, total: 0, totalPages: 1, successCount: 0, failedCount: 0 };

function renderLogPagination() {
  const container = $('#logPagination');
  if (!container) return;
  const hasPages = logState.total > 0 && logState.totalPages > 1;
  container.hidden = !hasPages;
  const prev = $('#btnLogPrev');
  const next = $('#btnLogNext');
  const info = $('#logPageInfo');
  if (prev) prev.disabled = logState.page <= 1;
  if (next) next.disabled = logState.page >= logState.totalPages;
  if (info) info.textContent = `第 ${logState.page} / ${logState.totalPages} 页`;
}

async function loadLogs(options = {}) {
  if (options.resetPage) logState.page = 1;
  const type = $('#logType').value.trim();
  const result = $('#logResult').value;
  try {
    const params = new URLSearchParams({ page: String(logState.page), pageSize: String(logState.pageSize) });
    if (type) params.set('type', type);
    if (result) params.set('result', result);
    const data = await http.get(`/api/logs?${params}`);
    const rows = data.logs || [];
    logState.page = Number(data.page) || 1;
    logState.pageSize = Number(data.pageSize) || logState.pageSize;
    logState.total = Number(data.total) || 0;
    logState.totalPages = Number(data.totalPages) || 1;
    logState.successCount = Number(data.successCount) || 0;
    logState.failedCount = Number(data.failedCount) || 0;
    AppState.visibleLogs = rows;
    EventBus.emit('logs:updated', { total: logState.total, failed: logState.failedCount });
    $('#logSummary').textContent = `共 ${logState.total} 条 · 成功 ${logState.successCount} · 失败 ${logState.failedCount}`;
    $('#logTable').innerHTML = rows.length ? `<table class="log-table"><thead><tr><th>时间</th><th>IP</th><th>操作</th><th>目标</th><th>结果</th></tr></thead><tbody>${rows.map(row => `<tr><td>${escapeHtml(formatTime(row.time))}</td><td>${escapeHtml(row.ip)}</td><td><span class="log-type">${escapeHtml(row.type)}</span></td><td title="${escapeHtml(row.target)}">${escapeHtml(row.target || '-')}</td><td><span class="log-result ${row.result === 'success' ? 'success' : 'failed'}">${row.result === 'success' ? '成功' : '失败'}</span></td></tr>`).join('')}</tbody></table>` : '<p class="empty-hint">暂无匹配日志</p>';
    renderLogPagination();
  } catch (error) {
    renderLogPagination();
    showToast(error.message, 'error');
  }
}

function exportVisibleLogs() {
  const rows = AppState.visibleLogs || [];
  if (!rows.length) return showToast('没有可导出的日志', 'info');
  const csv = ['时间,IP,操作,目标,结果', ...rows.map(row => [row.time, row.ip, row.type, row.target, row.result].map(value => `"${String(value || '').replace(/"/g, '""')}"`).join(','))].join('\n');
  const link = document.createElement('a'); link.href = URL.createObjectURL(new Blob([`\ufeff${csv}`], { type: 'text/csv;charset=utf-8' })); link.download = `panel-logs-${new Date().toISOString().slice(0, 10)}.csv`; link.click(); URL.revokeObjectURL(link.href);
}

function initLogger() {
  $('#btnLoadLogs').addEventListener('click', () => loadLogs());
  $('#btnExportLogs').addEventListener('click', exportVisibleLogs);
  $('#btnResetLogFilters').addEventListener('click', () => { $('#logType').value = ''; $('#logResult').value = ''; loadLogs({ resetPage: true }); });
  $('#logType').addEventListener('keydown', e => { if (e.key === 'Enter') loadLogs({ resetPage: true }); });
  $('#logResult').addEventListener('change', () => loadLogs({ resetPage: true }));
  $('#btnLogPrev').addEventListener('click', () => { if (logState.page > 1) { logState.page -= 1; loadLogs(); } });
  $('#btnLogNext').addEventListener('click', () => { if (logState.page < logState.totalPages) { logState.page += 1; loadLogs(); } });
  EventBus.on('tab:changed', tab => { if (tab === 'logs') loadLogs(); });
}
