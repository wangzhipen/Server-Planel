(() => {
  const root = document.querySelector('[data-v6-plugins]');
  if (!root || !globalThis.v6Api) return;
  const list = root.querySelector('[data-v6-plugin-list]'); const status = root.querySelector('[data-v6-plugin-status]');
  const esc = value => String(value ?? '').replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
  const load = async () => { try { const body = await v6Api.get('/api/v6/plugins'); const rows = body.plugins || []; list.innerHTML = rows.map(item => `<tr><td>${esc(item.name)}<small>${esc(item.description)}</small></td><td>${esc(item.version)}</td><td>${item.builtIn ? '核心内置' : '扩展'}</td><td>${item.enabled ? '启用' : '停用'}</td><td><button class="btn btn-secondary btn-sm" type="button" data-v6-plugin-toggle="${esc(item.id)}" data-enabled="${item.enabled ? 'false' : 'true'}">${item.enabled ? '停用' : '启用'}</button></td></tr>`).join('') || '<tr><td colspan="5" class="empty-hint">暂无插件</td></tr>'; status.textContent = '已加载'; } catch (error) { status.textContent = '失败'; list.innerHTML = `<tr><td colspan="5" class="empty-hint">${esc(error.message)}</td></tr>`; } };
  root.addEventListener('click', async event => { const button = event.target.closest('[data-v6-plugin-toggle]'); if (!button) return; try { await v6Api.patch(`/api/v6/plugins/${encodeURIComponent(button.dataset.v6PluginToggle)}`, { enabled: button.dataset.enabled === 'true' }); await load(); } catch (error) { status.textContent = error.message; } });
  load();
})();
