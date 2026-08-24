// V7.5 MCP connector status surface. This page only displays server-owned
// manifests; it never constructs tool URLs or bypasses the API client.
(() => {
  const list = document.querySelector('[data-v75-mcp-list]');
  const status = document.querySelector('[data-v75-mcp-status]');
  if (!list || !window.serverPanelApi) return;
  const text = (value) => String(value ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));
  const load = async () => {
    try {
      const response = await serverPanelApi.fetch('/api/v7/mcp/connectors', { credentials: 'same-origin' });
      const body = await response.json();
      if (!response.ok) throw new Error(body.message || 'MCP connectors unavailable');
      const items = body.connectors || [];
      list.innerHTML = items.length ? items.map((item) => {
        const manifest = item.manifest || {};
        return `<tr><td>${text(manifest.name || manifest.id)}</td><td>${text(manifest.version)}</td><td>${text(manifest.type)}</td><td>${text((manifest.capabilities || []).join(', '))}</td><td>${item.enabled ? 'enabled' : 'disabled'}</td></tr>`;
      }).join('') : '<tr><td colspan="5" class="empty-hint">暂无 Connector</td></tr>';
      if (status) status.textContent = `已加载 ${items.length} 个 Connector`;
    } catch (error) {
      list.innerHTML = `<tr><td colspan="5" class="empty-hint">${text(error.message)}</td></tr>`;
      if (status) status.textContent = '不可用';
    }
  };
  load();
})();
