/** Host context: the single selected Host identity shared by panel modules. */
(function (root) {
  let currentHostId = '';
  let initialized = false;
  let loading = false;
  let error = null;
  const listeners = new Set();

  function getHost(id) {
    if (!id || typeof HostStore === 'undefined' || typeof HostStore.list !== 'function') return null;
    return HostStore.list().find(host => String(host.id) === String(id)) || null;
  }
  function notify(host, reason = 'set') {
    const payload = { hostId: currentHostId, host, hosts: api.getAccessibleHosts(), loading, error, reason };
    listeners.forEach(listener => { try { listener(payload); } catch (error) { console.error('[HOST_CONTEXT_LISTENER]', error); } });
    if (typeof EventBus !== 'undefined') EventBus.emit('host:changed', payload);
  }

  const api = {
    init() {
      if (initialized) return api;
      initialized = true;
      currentHostId = String(typeof AppState !== 'undefined' ? AppState.activeHostId || '' : '');
      if (typeof EventBus !== 'undefined') {
        EventBus.on('auth:changed', authenticated => { if (!authenticated) api.clear('logout'); });
        EventBus.on('connection:changed', () => { const next = String(typeof AppState !== 'undefined' ? AppState.activeHostId || '' : ''); if (next !== currentHostId) api.setCurrentHost(next, 'connection'); });
        EventBus.on('hosts:changed', () => api.refresh());
      }
      return api;
    },
    getCurrentHostId() { return currentHostId; },
    getCurrentHost() { return getHost(currentHostId); },
    getAccessibleHosts() { return typeof HostStore !== 'undefined' && typeof HostStore.list === 'function' ? HostStore.list() : []; },
    isLoading() { return loading; },
    getError() { return error; },
    setLoading(value) { loading = Boolean(value); if (loading) error = null; notify(api.getCurrentHost(), 'loading'); },
    setError(value) { loading = false; error = value || null; notify(api.getCurrentHost(), 'error'); },
    bootstrap(requestedHostId = '') {
      const hosts = api.getAccessibleHosts();
      const routeHostId = requestedHostId || root.location?.hash?.match(/[?&]hostId=([^&]+)/)?.[1] || '';
      let decodedRouteHostId = '';
      try { decodedRouteHostId = decodeURIComponent(routeHostId); } catch { decodedRouteHostId = ''; }
      const candidates = [decodedRouteHostId, currentHostId, typeof AppState !== 'undefined' ? AppState.activeHostId : ''];
      const selected = candidates.find(id => id && hosts.some(host => String(host.id) === String(id))) || hosts[0]?.id || '';
      loading = false; error = null;
      return api.setCurrentHost(selected, 'bootstrap');
    },
    setCurrentHost(id, reason = 'set') {
      const nextId = String(id || '');
      if (nextId && !getHost(nextId)) throw new Error('服务器不存在或已删除');
      const changed = currentHostId !== nextId;
      currentHostId = nextId;
      if (typeof AppState !== 'undefined') AppState.activeHostId = nextId;
      if (changed || reason === 'refresh') notify(getHost(nextId), reason);
      return getHost(nextId);
    },
    clear(reason = 'clear') { loading = false; error = null; return api.setCurrentHost('', reason); },
    refresh() {
      if (currentHostId && !getHost(currentHostId)) {
        const fallback = api.getAccessibleHosts()[0]?.id || '';
        currentHostId = String(fallback);
        if (typeof AppState !== 'undefined') AppState.activeHostId = currentHostId;
        notify(getHost(currentHostId), 'fallback');
      } else if (currentHostId) {
        notify(getHost(currentHostId), 'refresh');
      }
      return api.getCurrentHost();
    },
    subscribe(listener) { if (typeof listener !== 'function') return () => {}; listeners.add(listener); return () => listeners.delete(listener); },
  };

  root.HostContext = api;
})(typeof window !== 'undefined' ? window : globalThis);
