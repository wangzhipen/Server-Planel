/** Host context: the single selected Host identity shared by panel modules. */
(function (root) {
  let currentHostId = '';
  let initialized = false;
  const listeners = new Set();

  function getHost(id) {
    if (!id || typeof HostStore === 'undefined' || typeof HostStore.list !== 'function') return null;
    return HostStore.list().find(host => String(host.id) === String(id)) || null;
  }
  function notify(host, reason = 'set') {
    const payload = { hostId: currentHostId, host, reason };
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
    setCurrentHost(id, reason = 'set') {
      const nextId = String(id || '');
      if (nextId && !getHost(nextId)) throw new Error('服务器不存在或已删除');
      const changed = currentHostId !== nextId;
      currentHostId = nextId;
      if (typeof AppState !== 'undefined') AppState.activeHostId = nextId;
      if (changed || reason === 'refresh') notify(getHost(nextId), reason);
      return getHost(nextId);
    },
    clear(reason = 'clear') { return api.setCurrentHost('', reason); },
    refresh() {
      if (currentHostId && !getHost(currentHostId)) {
        currentHostId = '';
        if (typeof AppState !== 'undefined') AppState.activeHostId = '';
        notify(null, 'removed');
      } else if (currentHostId) {
        notify(getHost(currentHostId), 'refresh');
      }
      return api.getCurrentHost();
    },
    subscribe(listener) { if (typeof listener !== 'function') return () => {}; listeners.add(listener); return () => listeners.delete(listener); },
  };

  root.HostContext = api;
})(typeof window !== 'undefined' ? window : globalThis);
