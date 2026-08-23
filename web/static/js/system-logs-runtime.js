(function () {
  'use strict';
  function ready(fn) { if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', fn); else fn(); }
  ready(function () {
    const root = document.querySelector('[data-v4-system-logs]');
    if (!root) return;
    const form = root.querySelector('[data-system-log-filter]');
    const list = root.querySelector('[data-system-log-list]');
    const summary = root.querySelector('[data-system-log-summary]');
    const previous = root.querySelector('[data-system-log-previous]');
    const next = root.querySelector('[data-system-log-next]');
    const pageInfo = root.querySelector('[data-system-log-page-info]');
    let offset = 0;
    const pageSize = 100;
    if (form && !form.querySelector('[name="hostId"]')) {
      form.insertAdjacentHTML('afterbegin', '<input name="hostId" placeholder="主机 ID" aria-label="筛选主机"><input name="from" type="datetime-local" aria-label="开始时间"><input name="to" type="datetime-local" aria-label="结束时间">');
    }
    const value = (item, key) => item[key] ?? item[key.charAt(0).toUpperCase() + key.slice(1)] ?? '';
    const esc = (text) => String(text ?? '').replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
    function query() { const params = new URLSearchParams(); new FormData(form).forEach((v, k) => { if (v) params.set(k, (k === 'from' || k === 'to') && String(v).length === 16 ? String(v) + ':00Z' : v); }); params.set('limit', String(pageSize)); params.set('offset', String(offset)); return params; }
    async function load() {
      try {
        const response = await serverPanelApi.fetch('/api/v4/system-logs?' + query().toString(), { credentials: 'same-origin', headers: { Accept: 'application/json' } });
        const data = await response.json();
        if (!response.ok) throw new Error(data.error || '日志加载失败');
        const items = data.logs || []; const total = Number(data.total) || 0; summary.textContent = '共 ' + total + ' 条日志';
        const page = Math.floor(offset / pageSize) + 1; pageInfo.textContent = '第 ' + page + ' / ' + Math.max(1, Math.ceil(total / pageSize)) + ' 页'; previous.disabled = offset === 0; next.disabled = offset + pageSize >= total;
        list.innerHTML = items.length ? items.map((item) => '<tr><td>' + esc(value(item, 'createdAt')) + '</td><td>' + esc(value(item, 'source')) + '</td><td>' + esc(value(item, 'level')) + '</td><td>' + esc(value(item, 'hostId') || '—') + '</td><td>' + esc(value(item, 'message')) + '</td></tr>').join('') : '<tr><td colspan="5" class="empty-hint">暂无日志</td></tr>';
      } catch (error) { list.innerHTML = '<tr><td colspan="5" class="empty-hint">' + esc(error.message) + '</td></tr>'; }
    }
    form.addEventListener('change', () => { offset = 0; load(); }); form.addEventListener('submit', (event) => { event.preventDefault(); offset = 0; load(); });
    root.querySelector('[data-system-log-refresh]').addEventListener('click', load);
    root.querySelector('[data-system-log-reset]').addEventListener('click', () => { form.reset(); offset = 0; load(); });
    previous.addEventListener('click', () => { offset = Math.max(0, offset - pageSize); load(); });
    next.addEventListener('click', () => { offset += pageSize; load(); });
    root.querySelector('[data-system-log-export]').addEventListener('click', () => { window.location.href = '/api/v4/system-logs?' + query().toString() + '&format=csv'; });
    load();
  });
}());
