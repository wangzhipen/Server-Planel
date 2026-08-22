(() => {
  const root = document.querySelector('[data-v6-host-groups]');
  if (!root || !globalThis.v6Api) return;
  const status = root.querySelector('[data-v6-hostmeta-status]'); const groups = root.querySelector('[data-v6-group-list]'); const tags = root.querySelector('[data-v6-tag-list]');
  const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
  const value = selector => String(root.querySelector(selector)?.value || '').trim();
  const load = async () => { try { const body = await v6Api.get('/api/v6/host-groups'); groups.innerHTML = (body.groups || []).map(item => `<tr><td>${esc(item.name)}</td><td>${esc(item.description)}</td><td><code>${esc(item.id)}</code></td></tr>`).join('') || '<tr><td colspan="3" class="empty-hint">暂无分组</td></tr>'; tags.innerHTML = (body.tags || []).map(item => `<tr><td>${esc(item.name)}</td><td>${esc(item.color)}</td><td><code>${esc(item.id)}</code></td></tr>`).join('') || '<tr><td colspan="3" class="empty-hint">暂无标签</td></tr>'; status.textContent = '已加载'; } catch (error) { status.textContent = error.message; } };
  root.querySelector('[data-v6-create-group]')?.addEventListener('click', async () => { try { await v6Api.post('/api/v6/host-groups', { kind: 'group', name: value('[data-v6-group-name]'), description: value('[data-v6-group-description]') }); await load(); } catch (error) { status.textContent = error.message; } });
  root.querySelector('[data-v6-create-tag]')?.addEventListener('click', async () => { try { await v6Api.post('/api/v6/host-groups', { kind: 'tag', name: value('[data-v6-tag-name]'), color: value('[data-v6-tag-color]') }); await load(); } catch (error) { status.textContent = error.message; } });
  root.querySelector('[data-v6-hostmeta-refresh]')?.addEventListener('click', load); load();
})();
