/** Panel router: route state, module lifecycle, auth guard, and safe URL persistence. */
(function (root) {
  let current = null;
  let started = false;
  function moduleFor(route) { return root.PanelModuleRegistry?.byRoute(route) || null; }
  function readHash() {
    const raw = String(root.location?.hash || '').replace(/^#\/?/, '');
    if (!raw) return null;
    const [route, query] = raw.split('?');
    const params = new URLSearchParams(query || '');
    return { route, hostId: params.get('hostId') || '' };
  }
  function writeHash(route, hostId) {
    const params = new URLSearchParams();
    if (hostId) params.set('hostId', hostId);
    const next = `#/${route}${params.toString() ? `?${params}` : ''}`;
    if (root.location.hash !== next) root.history.replaceState(null, '', next);
  }
  async function navigate(route, options = {}) {
    const target = moduleFor(route);
    if (!target) { root.showToast?.('页面不存在或已下线', 'error'); return false; }
    const publicRoutes = new Set(['connect']);
    if (!root.AppState?.isAuthenticated && !publicRoutes.has(target.route)) { root.$?.('#authOverlay')?.classList.add('active'); root.showToast?.('请先登录后继续操作', 'info'); return false; }
    if (target.hostScoped && options.hostId && root.HostContext) {
      try { root.HostContext.setCurrentHost(options.hostId, 'route'); } catch (error) { root.showToast?.(error.message || '服务器不存在或已删除', 'error'); return false; }
    }
    const previous = current;
    if (previous && previous.id !== target.id) { try { await previous.unmount(previous.context); } catch (error) { console.error('[PANEL_UNMOUNT]', error); } }
    current = { ...target, context: { route: target.route, hostId: root.HostContext?.getCurrentHostId?.() || '' } };
    const panel = root.$?.(`#panel-${target.route}`);
    root.$$('.tab').forEach(item => item.classList.toggle('active', item.dataset.tab === target.route));
    root.$$('.panel').forEach(item => item.classList.toggle('active', item.id === `panel-${target.route}`));
    try { await target.mount(panel, current.context); } catch (error) { console.error('[PANEL_MOUNT]', error); root.showToast?.(error.message || '页面加载失败', 'error'); }
    writeHash(target.route, current.context.hostId);
    root.EventBus?.emit('tab:changed', target.route);
    root.EventBus?.emit('panel:changed', current.context);
    return true;
  }
  const api = {
    init() {
      if (started) return api;
      started = true;
      root.addEventListener?.('hashchange', () => { const state = readHash(); if (state?.route) navigate(state.route, state); });
      root.EventBus?.on('host:changed', payload => { if (current?.route) writeHash(current.route, payload?.hostId || ''); });
      return api;
    },
    navigate,
    current() { return current; },
    readHash,
  };
  root.PanelRouter = api;
})(typeof window !== 'undefined' ? window : globalThis);
