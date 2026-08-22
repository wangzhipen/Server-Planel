(() => {
  const root = document.querySelector('[data-v4-transfers]');
  if (!root) return;
  const list = root.querySelector('[data-transfer-list]');
  const status = root.querySelector('[data-transfer-status]');
  const filter = root.querySelector('[data-transfer-status-filter]');
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
  const STATUS_LABELS = { pending: '等待', running: '传输中', interrupted: '已中断', success: '完成', failed: '失败', cancelled: '已取消' };
  const formatSize = (bytes) => {
    if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const index = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
    return `${(bytes / 1024 ** index).toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
  };
  const formatTime = (value) => { try { return value ? new Date(value).toLocaleString() : '--'; } catch (_) { return '--'; } };
  const state = { tasks: [], selected: null };
  const setStatusText = (text) => { if (status) status.textContent = text; };
  const render = () => {
    if (!list) return;
    const visible = filter?.value ? state.tasks.filter((task) => task.Status === filter.value) : state.tasks;
    if (!visible.length) {
      list.innerHTML = '<p class="empty-hint">暂无传输任务。</p>';
      return;
    }
    list.innerHTML = visible.map((task) => {
      const percent = task.Size > 0 ? Math.min(100, task.Transferred * 100 / task.Size).toFixed(0) : '0';
      const label = STATUS_LABELS[task.Status] || task.Status || '--';
      return `<button class="transfer-task ${state.selected === task.ID ? 'selected' : ''}" type="button" data-transfer-task="${escape(task.ID)}"><span class="transfer-task-main"><strong>${escape(task.SourcePath || '--')} → ${escape(task.DestinationPath || '--')}</strong><small>${formatSize(task.Transferred || 0)} / ${formatSize(task.Size || 0)} · ${escape(task.SourceHostID || '')} → ${escape(task.DestinationHostID || '')}</small></span><span class="transfer-percent">${percent}%</span><span class="transfer-status ${escape(task.Status)}">${escape(label)}</span></button>`;
    }).join('');
    list.querySelectorAll('[data-transfer-task]').forEach((item) => item.addEventListener('click', () => { state.selected = item.dataset.transferTask; renderDetail(); render(); }));
  };
  const renderDetail = () => {
    const detail = root.querySelector('#transferTaskDetail');
    if (!detail) return;
    const task = state.tasks.find((item) => item.ID === state.selected);
    if (!task) { detail.hidden = true; detail.innerHTML = ''; return; }
    const percent = task.Size > 0 ? Math.min(100, task.Transferred * 100 / task.Size).toFixed(0) : '0';
    const label = STATUS_LABELS[task.Status] || task.Status || '--';
    const action = task.Status === 'running' || task.Status === 'pending'
      ? `<button class="btn btn-secondary btn-sm" type="button" data-action="cancel" data-id="${escape(task.ID)}">取消</button>`
      : task.Status === 'interrupted' ? `<button class="btn btn-secondary btn-sm" type="button" data-action="resume" data-id="${escape(task.ID)}">恢复</button>` : '';
    detail.hidden = false;
    detail.innerHTML = `<div class="transfer-detail-head"><strong>${escape(task.SourcePath || '--')} → ${escape(task.DestinationPath || '--')}</strong><span class="transfer-status ${escape(task.Status)}">${escape(label)}</span></div><div class="progress-bar"><div class="progress-fill" style="width:${percent}%"></div></div><div class="transfer-detail-grid"><span>已传输 <b>${formatSize(task.Transferred || 0)}</b></span><span>总大小 <b>${formatSize(task.Size || 0)}</b></span><span>校验 <b>${escape(task.Checksum || '未设置')}</b></span><span>更新时间 <b>${formatTime(task.UpdatedAt || task.CreatedAt)}</b></span></div>${task.Error ? `<p class="transfer-error">${escape(task.Error)}</p>` : ''}<div class="transfer-detail-actions">${action}</div>`;
  };
  const load = async () => {
    const response = await serverPanelApi.fetch('/api/v4/transfers', { credentials: 'same-origin' });
    const body = await response.json();
    if (!response.ok) throw new Error(body.message || 'transfer list failed');
    state.tasks = body.tasks || [];
    render();
    renderDetail();
  };
  root.querySelector('[data-transfer-form]')?.addEventListener('submit', async (event) => {
    event.preventDefault(); setStatusText('正在创建');
    const data = new FormData(event.currentTarget);
    const task = { SourceType: 'agent', SourceHostID: data.get('sourceHostId'), SourcePath: data.get('sourcePath'), DestinationType: 'agent', DestinationHostID: data.get('destinationHostId'), DestinationPath: data.get('destinationPath'), Size: Number(data.get('size')), Checksum: data.get('checksum') };
    try {
      let response = await serverPanelApi.fetch('/api/v4/transfers', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(task) });
      let body = await response.json(); if (!response.ok) throw new Error(body.message || 'create failed');
      response = await serverPanelApi.fetch(`/api/v4/transfers/${encodeURIComponent(body.task.ID)}/start`, { method: 'POST', credentials: 'same-origin' });
      body = await response.json(); if (!response.ok) throw new Error(body.message || 'start failed');
      setStatusText('传输已启动'); await load();
    } catch (error) { setStatusText(error.message); }
  });
  root.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-action]'); if (!button) return;
    const id = button.dataset.id; const action = button.dataset.action;
    if (!id || !action) return;
    try {
      const response = await serverPanelApi.fetch(`/api/v4/transfers/${encodeURIComponent(id)}/${encodeURIComponent(action)}`, { method: 'POST', credentials: 'same-origin' });
      if (!response.ok) setStatusText('任务操作失败');
    } catch { setStatusText('任务操作失败'); }
    await load().catch(() => {});
  });
  root.querySelector('[data-transfer-refresh]')?.addEventListener('click', () => load().catch((error) => setStatusText(error.message || '任务加载失败')));
  filter?.addEventListener('change', render);
  load().catch(() => { setStatusText('任务加载失败'); });
  window.setInterval(() => { load().catch(() => {}); }, 2000);
})();
