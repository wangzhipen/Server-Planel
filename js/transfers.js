/** Durable Transfer Center client: task history, details, polling, cancellation, and browser-owned progress tracking. */
const TransferCenter = (() => {
  let poller = null;
  const activeStatuses = new Set(['pending', 'running', 'interrupted']);
  const labels = { pending: '等待', running: '传输中', interrupted: '已中断', success: '完成', failed: '失败', cancelled: '已取消' };
  const speed = value => value ? `${formatSize(value)}/s` : '--';
  const eta = value => !Number.isFinite(value) || value < 1 ? '--' : value < 60 ? `约 ${Math.ceil(value)} 秒` : value < 3600 ? `约 ${Math.ceil(value / 60)} 分钟` : `约 ${(value / 3600).toFixed(1)} 小时`;
  function renderList() {
    const node = $('#transferTaskList'); if (!node) return; const tasks = AppState.transfers;
    node.innerHTML = tasks.length ? tasks.map(task => `<button type="button" class="transfer-task${task.id === AppState.selectedTransferId ? ' selected' : ''}" data-transfer-id="${escapeHtml(task.id)}"><span class="transfer-status ${escapeHtml(task.status)}">${escapeHtml(labels[task.status] || task.status)}</span><span class="transfer-task-main"><strong>${escapeHtml(task.fileName)}</strong><small>${escapeHtml(task.type === 'sftp_upload' ? 'SSH 主机' : task.type === 'oss_upload' ? 'OSS 直传' : '面板存储')} · ${formatSize(task.transferredBytes)}/${formatSize(task.totalBytes)}</small></span><span class="transfer-percent">${Math.round(task.progressPercent || 0)}%</span></button>`).join('') : '<p class="empty-hint">暂无文件传输任务。</p>';
    node.querySelectorAll('[data-transfer-id]').forEach(item => item.addEventListener('click', () => select(item.dataset.transferId)));
  }
  function renderDetail(data) {
    const node = $('#transferTaskDetail'); if (!node) return; if (!data?.task) { node.hidden = true; return; }
    const task = data.task; const cancel = ['pending', 'running'].includes(task.status); const resume = task.status === 'interrupted' && task.resumeSupported; node.hidden = false;
    node.innerHTML = `<div class="transfer-detail-head"><strong>${escapeHtml(task.fileName)}</strong><span class="transfer-status ${escapeHtml(task.status)}">${escapeHtml(labels[task.status] || task.status)}</span></div><div class="progress-bar"><div class="progress-fill" style="width:${Math.max(0, Math.min(100, Number(task.progressPercent) || 0))}%"></div></div><div class="transfer-detail-grid"><span>已传输 <b>${formatSize(task.transferredBytes)} / ${formatSize(task.totalBytes)}</b></span><span>速度 <b>${speed(task.speedBytesPerSec)}</b></span><span>剩余 <b>${eta(task.etaSeconds)}</b></span><span>阶段 <b>${escapeHtml(task.phase || '--')}</b></span></div>${task.errorMessage ? `<p class="transfer-error">${escapeHtml(task.errorMessage)}</p>` : ''}<div class="transfer-detail-actions">${cancel ? '<button type="button" class="btn btn-danger btn-sm" id="btnCancelTransfer">取消传输</button>' : ''}${resume ? '<button type="button" class="btn btn-secondary btn-sm" id="btnResumeTransfer">恢复传输</button>' : ''}</div>`;
    $('#btnCancelTransfer')?.addEventListener('click', () => cancelTask(task.id)); $('#btnResumeTransfer')?.addEventListener('click', () => resumeTask(task.id));
  }
  async function load() {
    if (!AppState.isAuthenticated) return; const request = ++AppState.transferRequest;
    try { const filter = $('#transferTaskStatus')?.value; const data = await http.get(`/api/transfers?limit=30${filter ? `&status=${encodeURIComponent(filter)}` : ''}`); if (request !== AppState.transferRequest) return; AppState.transfers = data.tasks || []; renderList(); if (AppState.selectedTransferId) await select(AppState.selectedTransferId, request); }
    catch (error) { if (request === AppState.transferRequest) $('#transferTaskList').innerHTML = `<p class="empty-hint">传输任务加载失败：${escapeHtml(error.message)}</p>`; }
  }
  async function select(id, request = ++AppState.transferRequest) { AppState.selectedTransferId = id; renderList(); try { const data = await http.get(`/api/transfers/${encodeURIComponent(id)}`); if (request === AppState.transferRequest) renderDetail(data); } catch (error) { if (request === AppState.transferRequest) showToast(error.message, 'error'); } }
  async function create(input) { const data = await http.post('/api/transfers', input); await load(); return data.task; }
  async function cancelTask(id) { try { await http.post(`/api/transfers/${encodeURIComponent(id)}/cancel`, {}); showToast('已请求取消传输', 'info'); await load(); } catch (error) { showToast(error.message, 'error'); } }
  async function resumeTask(id) { try { await http.post(`/api/transfers/${encodeURIComponent(id)}/resume`, {}); showToast('传输已恢复', 'success'); await load(); } catch (error) { showToast(error.message, 'error'); } }
  function activate() {
    load();
    if (poller) return;
    poller = setInterval(() => { if (AppState.isAuthenticated && AppState.transfers.some(task => activeStatuses.has(task.status))) load(); }, 2000);
    AppState.transferPoller = poller;
  }
  function deactivate() { if (poller) clearInterval(poller); poller = null; AppState.transferPoller = null; }
  function init() { $('#btnRefreshTransfers')?.addEventListener('click', load); $('#transferTaskStatus')?.addEventListener('change', load); EventBus.on('upload:complete', () => { if (PanelRouter?.current?.()?.route === 'upload') load(); }); }
  function reset() { AppState.transferRequest += 1; AppState.transfers = []; AppState.selectedTransferId = ''; deactivate(); const node = $('#transferTaskList'); if (node) node.innerHTML = '<p class="empty-hint">登录后可查看传输任务。</p>'; renderDetail(null); }
  return { init, activate, deactivate, load, select, create, reset };
})();
