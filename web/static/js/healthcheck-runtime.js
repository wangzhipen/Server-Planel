(function () {
  'use strict';
  const ready = (fn) => document.readyState === 'loading' ? document.addEventListener('DOMContentLoaded', fn) : fn();
  ready(function () {
    const root = document.querySelector('[data-v4-health-checks]'); if (!root) return;
    const host = root.querySelector('[data-health-host]'), list = root.querySelector('[data-health-list]'), summary = root.querySelector('[data-health-summary]'), message = root.querySelector('[data-health-message]');
    const value = (item, key) => item[key] ?? item[key.charAt(0).toUpperCase() + key.slice(1)] ?? '';
    const esc = (v) => String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;' }[c]));
    async function request(url, options) { const response = await serverPanelApi.fetch(url, Object.assign({ credentials: 'same-origin', headers: { Accept: 'application/json' } }, options || {})); const data = await response.json().catch(() => ({})); if (!response.ok) throw new Error(data.message || ('HTTP ' + response.status)); return data; }
    function render(items) { summary.textContent = '共 ' + items.length + ' 条巡检记录'; list.innerHTML = items.length ? items.map((item) => { const details = (value(item, 'items') || []).map((part) => value(part, 'metric') + ':' + value(part, 'status')).join('、'); return '<tr><td>' + esc(value(item, 'createdAt')) + '</td><td>' + esc(value(item, 'hostId')) + '</td><td>' + esc(value(item, 'score')) + '</td><td>' + esc(value(item, 'status')) + '</td><td>' + esc(details) + '</td></tr>'; }).join('') : '<tr><td colspan="5" class="empty-hint">暂无巡检结果</td></tr>'; }
    async function load() { try { const query = host.value ? '?hostId=' + encodeURIComponent(host.value) : ''; const data = await request('/api/v4/health-checks' + query); render(data.checks || []); message.hidden = true; } catch (error) { message.hidden = false; message.textContent = error.message; } }
    root.querySelector('[data-health-refresh]').addEventListener('click', load);
    root.querySelector('[data-health-run]').addEventListener('click', async function () { if (!host.value) { message.hidden = false; message.textContent = '请选择主机'; return; } try { await request('/api/v4/health-checks', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify({ hostId: host.value }) }); await load(); } catch (error) { message.hidden = false; message.textContent = error.message; } });
    host.addEventListener('change', load); load();
  });
}());
