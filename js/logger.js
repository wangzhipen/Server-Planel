/** 审计日志列表。 */
async function loadLogs() {
  const type = $('#logType').value.trim();
  try {
    const data = await http.get(`/api/logs${type ? `?type=${encodeURIComponent(type)}` : ''}`);
    const rows = data.logs || [];
    $('#logTable').innerHTML = rows.length ? `<table class="log-table"><thead><tr><th>时间</th><th>IP</th><th>操作</th><th>目标</th><th>结果</th></tr></thead><tbody>${rows.map(row => `<tr><td>${escapeHtml(formatTime(row.time))}</td><td>${escapeHtml(row.ip)}</td><td>${escapeHtml(row.type)}</td><td>${escapeHtml(row.target)}</td><td>${escapeHtml(row.result)}</td></tr>`).join('')}</tbody></table>` : '<p class="empty-hint">暂无日志</p>';
  } catch (error) { showToast(error.message, 'error'); }
}
function initLogger() { $('#btnLoadLogs').addEventListener('click', loadLogs); }
