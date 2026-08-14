/** Shared Header Host selector synchronized with HostContext. */
(function (root) {
  let initialized = false;
  function select() { return root.$?.('#globalHostSelector') || null; }
  function store() { return typeof HostStore !== 'undefined' ? HostStore : root.HostStore; }
  function state() { return typeof AppState !== 'undefined' ? AppState : root.AppState; }
  function events() { return typeof EventBus !== 'undefined' ? EventBus : root.EventBus; }
  function connectionLabel(host) { return host?.connectionMode === 'agent' ? 'Agent' : 'Direct'; }
  function statusLabel(host) { if (!host) return '未选择主机'; if (host.connectionMode === 'agent') return host.connectionStatus === 'online' ? '在线' : host.agentRegistered ? '离线' : '等待注册'; return host.lastConnectedAt ? '已验证' : '未连接'; }
  function renderReadonly(host) {
    root.document?.querySelectorAll?.('[data-host-context-display]').forEach(node => {
      node.innerHTML = host ? `<span class="ui-status-dot ${host.connectionMode === 'agent' && host.connectionStatus !== 'online' ? 'offline' : 'online'}"></span><strong>${root.escapeHtml(host.name || host.host)}</strong><span>${root.escapeHtml(host.host || '')}</span><em>${connectionLabel(host)}</em><small>${statusLabel(host)}</small>` : '<span class="ui-status-dot"></span><strong>未选择主机</strong><span>请使用顶部主机选择器</span>';
    });
  }
  function render() {
    const target = select(); const hostStore = store(); if (!target || !hostStore) return;
    const selected = root.HostContext?.getCurrentHostId?.() || state()?.activeHostId || '';
    const hosts = hostStore.list?.() || [];
    target.innerHTML = '<option value="">选择服务器</option>' + hosts.filter(host => host.enabled !== false).map(host => `<option value="${root.escapeHtml(host.id)}">${root.escapeHtml(host.name || host.host)} · ${root.escapeHtml(host.host || '')} · ${connectionLabel(host)} · ${statusLabel(host)}</option>`).join('');
    target.value = hosts.some(host => host.id === selected) ? selected : '';
    target.disabled = !state()?.isAuthenticated || !hosts.length;
    renderReadonly(hosts.find(host => host.id === target.value) || null);
  }
  const api = { init() { if (initialized) return api; initialized = true; select()?.addEventListener('change', event => { try { root.HostContext?.setCurrentHost(event.target.value, 'header'); } catch (error) { root.showToast?.(error.message, 'error'); render(); } }); events()?.on('auth:changed', render); events()?.on('connection:changed', render); events()?.on('hosts:changed', render); events()?.on('host:changed', render); render(); return api; }, refresh: render };
  root.PanelHostSelector = api;
})(typeof window !== 'undefined' ? window : globalThis);
