/** Shared Header Host selector synchronized with HostContext. */
(function (root) {
  let initialized = false;
  function select() { return root.$?.('#globalHostSelector') || null; }
  function render() {
    const target = select(); if (!target || typeof root.HostStore === 'undefined') return;
    const selected = root.HostContext?.getCurrentHostId?.() || root.AppState?.activeHostId || '';
    const hosts = root.HostStore.list?.() || [];
    target.innerHTML = '<option value="">选择服务器</option>' + hosts.filter(host => host.enabled !== false).map(host => `<option value="${root.escapeHtml(host.id)}">${root.escapeHtml(host.name || host.host)}</option>`).join('');
    target.value = hosts.some(host => host.id === selected) ? selected : '';
    target.disabled = !root.AppState?.isAuthenticated || !hosts.length;
  }
  const api = { init() { if (initialized) return api; initialized = true; select()?.addEventListener('change', event => { try { root.HostContext?.setCurrentHost(event.target.value, 'header'); } catch (error) { root.showToast?.(error.message, 'error'); render(); } }); root.EventBus?.on('auth:changed', render); root.EventBus?.on('connection:changed', render); root.EventBus?.on('host:changed', render); render(); return api; }, refresh: render };
  root.PanelHostSelector = api;
})(typeof window !== 'undefined' ? window : globalThis);
