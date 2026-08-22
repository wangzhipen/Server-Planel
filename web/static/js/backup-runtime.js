(function () {
  'use strict';
  const ready = (fn) => document.readyState === 'loading' ? document.addEventListener('DOMContentLoaded', fn) : fn();
  ready(function () {
    const root = document.querySelector('[data-v4-backups]'); if (!root) return;
    const list = root.querySelector('[data-backup-list]'), summary = root.querySelector('[data-backup-summary]'), message = root.querySelector('[data-backup-message]'), kind = root.querySelector('[data-backup-kind]');
    const value = (item, key) => item[key] ?? item[key.charAt(0).toUpperCase() + key.slice(1)] ?? '';
    const esc = (v) => String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;' }[c]));
    async function request(url, options) { const response = await serverPanelApi.fetch(url, Object.assign({ credentials: 'same-origin', headers: { Accept: 'application/json' } }, options || {})); const data = await response.json().catch(() => ({})); if (!response.ok) throw new Error(data.message || ('HTTP ' + response.status)); return data; }
    function render(items) { summary.textContent = '共 ' + items.length + ' 个备份'; list.innerHTML = items.length ? items.map((item) => '<tr><td>' + esc(value(item, 'createdAt')) + '</td><td>' + esc(value(item, 'kind')) + '</td><td>' + esc(value(item, 'size')) + '</td><td><code>' + esc(value(item, 'sha256')) + '</code></td><td><button class="btn btn-secondary btn-sm" type="button" data-backup-restore="' + esc(value(item, 'id')) + '">恢复</button></td></tr>').join('') : '<tr><td colspan="5" class="empty-hint">暂无备份</td></tr>'; list.querySelectorAll('[data-backup-restore]').forEach((button) => button.addEventListener('click', () => restore(button.dataset.backupRestore))); }
    async function load() { try { const data = await request('/api/v4/backups?limit=50'); render(data.backups || []); message.hidden = true; } catch (error) { message.hidden = false; message.textContent = error.message; } }
    async function restore(id) { if (!window.confirm('恢复后将替换服务端配置的目标文件，继续吗？')) return; try { await request('/api/v4/backups/' + encodeURIComponent(id) + '/restore', { method: 'POST' }); await load(); } catch (error) { message.hidden = false; message.textContent = error.message; } }
    root.querySelector('[data-backup-refresh]').addEventListener('click', load);
    root.querySelector('[data-backup-create]').addEventListener('click', async function () { try { await request('/api/v4/backups', { method: 'POST', headers: { 'Content-Type': 'application/json', Accept: 'application/json' }, body: JSON.stringify({ kind: kind.value }) }); await load(); } catch (error) { message.hidden = false; message.textContent = error.message; } });
    load();
  });
}());
