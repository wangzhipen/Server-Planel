/** Panel router: route state, module lifecycle, auth guard, and safe URL persistence. */
(function (root) {
  let current = null;
  let started = false;
  const getOne = selector => typeof $ === 'function' ? $(selector) : root.document?.querySelector(selector);
  const getAll = selector => typeof $$ === 'function' ? $$(selector) : [...(root.document?.querySelectorAll(selector) || [])];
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
  function panelFor(module) {
    return getOne(`#${module.panelId || `panel-${module.route}`}`) || null;
  }
  function setPanelState(module) {
    const panel = panelFor(module);
    getAll('.panel').forEach(item => item.classList.toggle('active', item === panel));
    root.PanelNavigation?.setActive?.(module.route);
    return panel;
  }
  function contextFor(module) {
    return Object.freeze({
      route: module.route,
      moduleId: module.id,
      hostId: root.HostContext?.getCurrentHostId?.() || '',
      host: root.HostContext?.getCurrentHost?.() || null,
      panel: panelFor(module),
    });
  }
  async function navigate(route, options = {}) {
    const target = moduleFor(route);
    if (!target) { root.showToast?.('页面不存在或已下线', 'error'); return false; }
    const publicRoutes = new Set(['connect']);
    if (!(typeof AppState !== 'undefined' && AppState.isAuthenticated) && !publicRoutes.has(target.route)) { getOne('#authOverlay')?.classList.add('active'); root.showToast?.('请先登录后继续操作', 'info'); return false; }
    if (target.hostScoped && options.hostId && root.HostContext) {
      try { root.HostContext.setCurrentHost(options.hostId, 'route'); } catch (error) { root.showToast?.(error.message || '服务器不存在或已删除', 'error'); return false; }
    }
    if (target.hostScoped && !root.HostContext?.getCurrentHostId?.()) {
      root.showToast?.('请选择服务器后继续操作', 'info');
      return false;
    }
    const previous = current;
    if (previous?.id === target.id && !options.force) {
      writeHash(target.route, root.HostContext?.getCurrentHostId?.() || '');
      return true;
    }
    if (previous) {
      try { await previous.unmount(previous.context); } catch (error) { console.error('[PANEL_UNMOUNT]', error); }
    }
    const context = contextFor(target);
    current = { ...target, context };
    const panel = setPanelState(target);
    try { await target.mount(panel, context); } catch (error) { console.error('[PANEL_MOUNT]', error); root.showToast?.(error.message || '页面加载失败', 'error'); }
    writeHash(target.route, current.context.hostId);
    if (typeof EventBus !== 'undefined') {
      EventBus.emit('tab:changed', target.route);
      EventBus.emit('panel:changed', current.context);
    }
    return true;
  }
  const api = {
    init() {
      if (started) return api;
      started = true;
      root.addEventListener?.('hashchange', () => { const state = readHash(); if (state?.route) navigate(state.route, state); });
      if (typeof EventBus !== 'undefined') EventBus.on('host:changed', payload => {
        if (!current) return;
        writeHash(current.route, payload?.hostId || '');
        if (current.hostScoped) navigate(current.route, { force: true });
      });
      return api;
    },
    navigate,
    current() { return current; },
    stop() { if (!current) return Promise.resolve(); const previous = current; current = null; return Promise.resolve(previous.unmount(previous.context)); },
    readHash,
  };
  root.PanelRouter = api;
})(typeof window !== 'undefined' ? window : globalThis);
