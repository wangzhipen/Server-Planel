// Frontend bootstrap is the single dependency boundary for page runtimes.
// It keeps serverPanelApi defined while the versioned client is loading and
// gives a visible, non-exceptional state if the client cannot initialize.
(() => {
  let resolveReady;
  let ready = false;
  const readyPromise = new Promise((resolve) => {
    resolveReady = resolve;
  });

  const showStatus = (text, state = 'initializing') => {
    const render = () => {
      let node = document.getElementById('frontendBootstrapStatus');
      if (!node) {
        node = document.createElement('div');
        node.id = 'frontendBootstrapStatus';
        node.setAttribute('role', 'status');
        node.style.cssText = 'position:fixed;top:0;left:0;right:0;z-index:2147483647;padding:8px 12px;background:#1f2937;color:#f9fafb;text-align:center;font:13px/1.4 system-ui,sans-serif';
        document.body.prepend(node);
      }
      node.dataset.state = state;
      node.textContent = text;
    };
    if (document.body) render();
    else document.addEventListener('DOMContentLoaded', render, { once: true });
  };

  const hideStatus = () => document.getElementById('frontendBootstrapStatus')?.remove();
  const adopt = (api) => {
    if (ready || !api || typeof api.fetch !== 'function') return api;
    ready = true;
    resolveReady(api);
    hideStatus();
    return api;
  };
  const fail = (error) => {
    if (ready) return;
    showStatus('System initializing...', 'error');
  };

  const proxy = {
    ready: readyPromise,
    whenReady: (callback) => readyPromise.then(callback),
    get: (...args) => readyPromise.then((api) => api.get(...args)),
    post: (...args) => readyPromise.then((api) => api.post(...args)),
    request: (...args) => readyPromise.then((api) => api.request(...args)),
    fetch: (...args) => readyPromise.then((api) => api.fetch(...args)),
    path: (...args) => readyPromise.then((api) => api.path(...args)),
    syncRuntime: (...args) => readyPromise.then((api) => api.syncRuntime(...args)),
    adopt,
    fail,
  };

  globalThis.serverPanelBootstrap = proxy;
  // Fetch the unversioned runtime manifest before page runtimes start. The
  // API client repeats this check with the generated contract hash; this early
  // probe makes a stale shell visible instead of allowing an old page script
  // to fail with a raw global-object exception.
  proxy.runtime = globalThis.fetch('/api/runtime', { credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' } })
    .then(response => response.ok ? response.json() : Promise.reject(new Error(`runtime manifest ${response.status}`)))
    .then(manifest => { globalThis.serverPanelRuntimeManifest = manifest.manifest || manifest.runtime || manifest; globalThis.dispatchEvent(new CustomEvent('serverpanel:runtime-manifest', { detail: globalThis.serverPanelRuntimeManifest })); return globalThis.serverPanelRuntimeManifest; })
    .catch(error => { fail(error); return null; });
  if (!globalThis.serverPanelApi) globalThis.serverPanelApi = proxy;
  globalThis.addEventListener('serverpanel:api-ready', (event) => adopt(event.detail?.api || globalThis.serverPanelApi));
  globalThis.addEventListener('serverpanel:api-error', (event) => fail(event.detail?.error));
  globalThis.setTimeout(() => {
    if (!ready) showStatus('System initializing...', 'initializing');
  }, 1500);
})();
