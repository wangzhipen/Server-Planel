(() => {
  if (globalThis.serverPanelApi) {
    globalThis.v6Api = Object.freeze({
      get: url => globalThis.serverPanelApi.request(url, { method: 'GET' }),
      post: (url, body) => globalThis.serverPanelApi.request(url, { method: 'POST', body }),
      patch: (url, body) => globalThis.serverPanelApi.request(url, { method: 'PATCH', body }),
      delete: url => globalThis.serverPanelApi.request(url, { method: 'DELETE' })
    });
    return;
  }
  const request = async (url, options = {}) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', headers: { Accept: 'application/json', ...(options.headers || {}) }, ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || `请求失败（${response.status}）`);
    return body;
  };
  globalThis.v6Api = Object.freeze({ get: url => request(url), post: (url, body) => request(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }), patch: (url, body) => request(url, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }), delete: url => request(url, { method: 'DELETE' }) });
})();
