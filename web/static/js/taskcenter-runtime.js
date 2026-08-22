(function () {
  'use strict';
  function ready(fn) { if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', fn); else fn(); }
  ready(function () {
    const root = document.querySelector('[data-v4-task-center]');
    if (!root) return;
    const list = root.querySelector('[data-task-list]');
    const summary = root.querySelector('[data-task-summary]');
    const filter = root.querySelector('[data-task-filter]');
    const detail = root.querySelector('[data-task-detail]');
    const detailName = root.querySelector('[data-task-detail-name]');
    const detailMessage = root.querySelector('[data-task-detail-message]');
    const detailError = root.querySelector('[data-task-detail-error]');
    const logs = root.querySelector('[data-task-logs]');
    const retry = root.querySelector('[data-task-retry]');
    const cancel = root.querySelector('[data-task-cancel]');
    let selected = null;
    const value = (item, key) => item[key] ?? item[key.charAt(0).toUpperCase() + key.slice(1)] ?? '';
    const labels = { queued: '排队', running: '运行中', paused: '已暂停', success: '成功', failed: '失败', cancelled: '已取消' };
    const sourceLabels = { transfer: '文件传输', software: '软件部署', operations: '主机操作', docker: 'Docker', batch: '批量任务' };
    const esc = (text) => String(text ?? '').replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
    async function request(url, options) {
      const response = await serverPanelApi.fetch(url, Object.assign({ credentials: 'same-origin', headers: { 'Accept': 'application/json' } }, options || {}));
      const data = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(data.error || data.message || ('HTTP ' + response.status));
      return data;
    }
    function query() {
      const params = new URLSearchParams();
      new FormData(filter).forEach((v, k) => { if (v) params.set(k, v); });
      params.set('limit', '50');
      return params.toString();
    }
    function render(items, total) {
      summary.textContent = '共 ' + total + ' 个任务';
      if (!items.length) { list.innerHTML = '<tr><td colspan="7" class="empty-hint">暂无任务</td></tr>'; return; }
      list.innerHTML = items.map((item) => {
        const id = value(item, 'id');
        const status = value(item, 'status');
        const progress = Number(value(item, 'progress')) || 0;
        const source = value(item, 'source');
        const terminal = status === 'success' || status === 'failed' || status === 'cancelled';
        const cancellable = terminal || source === 'docker';
        return '<tr data-task-id="' + esc(id) + '"><td><button class="btn btn-link" type="button" data-task-open="' + esc(id) + '">' + esc(value(item, 'name')) + '</button></td><td>' + esc(sourceLabels[source] || source) + '</td><td>' + esc(value(item, 'hostId') || '—') + '</td><td>' + esc(labels[status] || status) + '</td><td>' + progress + '%</td><td>' + esc(value(item, 'updatedAt') || '') + '</td><td>' + (cancellable ? '' : '<button class="btn btn-secondary btn-sm" type="button" data-task-cancel-id="' + esc(id) + '">取消</button>') + '</td></tr>';
      }).join('');
      list.querySelectorAll('[data-task-open]').forEach((button) => button.addEventListener('click', () => openTask(button.dataset.taskOpen)));
      list.querySelectorAll('[data-task-cancel-id]').forEach((button) => button.addEventListener('click', () => act(button.dataset.taskCancelId, 'cancel')));
    }
    async function load() {
      try { const data = await request('/api/v4/tasks?' + query()); render(data.tasks || [], Number(data.total) || 0); }
      catch (error) { list.innerHTML = '<tr><td colspan="7" class="empty-hint">任务加载失败：' + esc(error.message) + '</td></tr>'; }
    }
    async function openTask(id) {
      try {
        const data = await request('/api/v4/tasks/' + encodeURIComponent(id));
        const task = data.task || {};
        selected = value(task, 'id'); detail.hidden = false;
        detailName.textContent = value(task, 'name') || '任务详情';
        detailMessage.textContent = (labels[value(task, 'status')] || value(task, 'status')) + ' · ' + (value(task, 'message') || '');
        detailError.textContent = value(task, 'errorMessage') || '';
        retry.hidden = !['failed', 'cancelled'].includes(value(task, 'status'));
        cancel.hidden = ['success', 'failed', 'cancelled'].includes(value(task, 'status')) || value(task, 'source') === 'docker';
        const logData = await request('/api/v4/tasks/' + encodeURIComponent(selected) + '/logs');
        logs.textContent = (logData.logs || []).map((item) => '[' + value(item, 'stream') + '] ' + value(item, 'message')).join('\n');
      } catch (error) { detail.hidden = false; detailMessage.textContent = error.message; logs.textContent = ''; }
    }
    async function act(id, action) {
      try { await request('/api/v4/tasks/' + encodeURIComponent(id) + '/' + action, { method: 'POST' }); await load(); await openTask(id); }
      catch (error) { detail.hidden = false; detailMessage.textContent = error.message; }
    }
    filter.addEventListener('change', load);
    root.querySelector('[data-task-refresh]').addEventListener('click', load);
    root.querySelector('[data-task-reset]').addEventListener('click', function () { filter.reset(); load(); });
    retry.addEventListener('click', () => { if (selected) act(selected, 'retry'); });
    cancel.addEventListener('click', () => { if (selected) act(selected, 'cancel'); });
    load();
  });
}());
