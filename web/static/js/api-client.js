// The only browser-side HTTP client. Go owns paths, permissions and error
// semantics; page runtimes may use api.xxx() from the generated registry.
(() => {
  const contract = globalThis.SERVER_PANEL_API_CONTRACT || { hash: '', api: {} };
  const nativeFetch = globalThis.fetch.bind(globalThis);
  let startupMeta = null;
  let syncPromise = null;
  const dispatch = (name, detail) => globalThis.dispatchEvent(new CustomEvent(name, { detail }));

  const readBody = async response => {
    const text = await response.text();
    if (!text) return {};
    try { return JSON.parse(text); } catch { return { output: text }; }
  };

  const checkResponseContract = response => {
    const responseContract = response.headers.get('X-API-Contract');
    if (responseContract && contract.hash && responseContract !== contract.hash) {
      syncRuntime(true).catch(error => dispatch('serverpanel:runtime-error', { error }));
    }
    return response;
  };
  const fetchWithPolicy = async (input, options = {}, reportStatus = true) => {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), options.timeout || 20000);
    const requestOptions = {
      credentials: 'same-origin',
      ...options,
      signal: options.signal || controller.signal,
    };
    let response;
    try {
      response = await nativeFetch(input, requestOptions);
    } catch (error) {
      const timedOut = error?.name === 'AbortError' && !options.signal;
      const failure = new Error(timedOut ? '请求超时' : (error?.message || '网络请求失败'));
      failure.code = timedOut ? 'TIMEOUT' : 'NETWORK_ERROR';
      failure.cause = error;
      dispatch(timedOut ? 'serverpanel:timeout' : 'serverpanel:network-error', { error: failure, input });
      throw failure;
    } finally {
      clearTimeout(timeout);
    }
    if (reportStatus && !response.ok) {
      const error = new Error(`请求失败（${response.status}）`);
      error.status = response.status;
      error.requestId = response.headers.get('X-Request-ID') || '';
      dispatch(`serverpanel:http-${response.status}`, { error, response, input });
    }
    return checkResponseContract(response);
  };
  const checkedFetch = (input, options = {}) => fetchWithPolicy(input, options);
  // Existing page runtimes are intentionally kept during the migration. This
  // boundary gives even those legacy fetch callers the same contract check and
  // request credentials while their endpoint calls are being registered.
  globalThis.fetch = checkedFetch;

  const syncRuntime = async (force = false) => {
    if (syncPromise && !force) return syncPromise;
    syncPromise = nativeFetch('/api/runtime', { credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' } })
      .then(response => response.status === 404 ? nativeFetch('/api/v7/runtime', { credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' } }) : response)
      .then(async response => {
        const body = await readBody(response);
        if (!response.ok) throw new Error(body.message || `运行时检查失败（${response.status}）`);
        const raw = body.manifest || body.runtime || body;
        const meta = {
          ...raw,
          serverVersion: raw.serverVersion || raw.version || body.version,
          buildCommit: raw.buildCommit || raw.commit || body.commit,
          featureManifestHash: raw.featureManifestHash || body.featureManifestHash || '',
          mcpContractHash: raw.mcpContractHash || body.mcpContractHash || '',
          providerCapabilityHash: raw.providerCapabilityHash || body.providerCapabilityHash || '',
          frontendVersion: raw.frontendVersion || raw.version || body.version,
          apiContractHash: raw.apiContractHash || body.apiContractHash,
          frontendHash: raw.frontendHash || body.frontendHash,
        };
        const previous = startupMeta;
        startupMeta = meta;
        const contractChanged = Boolean(contract.hash && meta.apiContractHash && contract.hash !== meta.apiContractHash);
        const identityChanged = Boolean(previous && (
          previous.serverVersion !== meta.serverVersion
          || previous.buildCommit !== meta.buildCommit
          || previous.frontendVersion !== meta.frontendVersion
          || previous.frontendHash !== meta.frontendHash
          || previous.featureManifestHash !== meta.featureManifestHash
          || previous.mcpContractHash !== meta.mcpContractHash
          || previous.providerCapabilityHash !== meta.providerCapabilityHash
          || previous.apiContractHash !== meta.apiContractHash
        ));
        if (contractChanged || identityChanged) {
          if (identityChanged) dispatch('serverpanel:runtime-changed', { previous, runtime: meta });
          if (contractChanged) dispatch('serverpanel:contract-mismatch', { expected: contract.hash, actual: meta.apiContractHash, runtime: meta });
          const guard = `${meta.serverVersion || ''}:${meta.buildCommit || ''}:${meta.apiContractHash || ''}:${meta.frontendHash || ''}:${meta.featureManifestHash || ''}:${meta.mcpContractHash || ''}:${meta.providerCapabilityHash || ''}`;
          const seen = sessionStorage.getItem('serverpanel-runtime-reload');
          if (seen !== guard) {
            sessionStorage.setItem('serverpanel-runtime-reload', guard);
            location.reload();
          }
        } else if (previous && (previous.serverVersion !== meta.serverVersion || previous.apiContractHash !== meta.apiContractHash)) {
          dispatch('serverpanel:runtime-changed', { previous, runtime: meta });
        }
        return meta;
      })
      .finally(() => { syncPromise = null; });
    return syncPromise;
  };

  const request = async (route, options = {}) => {
    const entry = typeof route === 'string' ? null : route;
    const url = typeof route === 'string' ? route : entry.path;
    const headers = { Accept: 'application/json', ...(options.headers || {}) };
    if (options.body !== undefined && !headers['Content-Type']) headers['Content-Type'] = 'application/json';
    const response = await fetchWithPolicy(url, { credentials: 'same-origin', ...options, body: options.body === undefined ? undefined : (typeof options.body === 'string' ? options.body : JSON.stringify(options.body)), headers }, false);
    const body = await readBody(response);
    checkResponseContract(response);
    if (!response.ok) {
      const error = new Error(body.message || `请求失败（${response.status}）`);
      error.status = response.status;
      error.requestId = response.headers.get('X-Request-ID') || '';
      dispatch(`serverpanel:http-${response.status}`, { error, body, response });
      throw error;
    }
    return body;
  };

  const pathFor = (name, params = {}) => {
    const route = contract.api?.[name];
    if (!route) throw new Error(`未知 API Contract：${name}`);
    return Object.keys(params).reduce((path, key) => path.replace(`{${key}}`, encodeURIComponent(params[key])), route.path);
  };
  const api = Object.freeze({
    get: (name, params, options) => request(pathFor(name, params), { ...options, method: 'GET' }),
    post: (name, params, body, options) => request(pathFor(name, params), { ...options, method: 'POST', body }),
    // Response-compatible seam for legacy page runtimes during the V7.2
    // migration. It still performs credentials and X-API-Contract checks.
    fetch: checkedFetch,
    request,
    path: pathFor,
    syncRuntime,
    contract,
    get startupMeta() { return startupMeta; }
  });
  const publishReady = () => {
    // frontend-bootstrap owns the serverPanelApi proxy until this check has
    // passed; page runtimes never observe an unvalidated concrete client.
    globalThis.api = api;
    globalThis.serverPanelBootstrap?.adopt(api);
    globalThis.dispatchEvent(new CustomEvent('serverpanel:api-ready', { detail: { api } }));
  };
  const runtimeGate = globalThis.serverPanelBootstrap?.runtime || Promise.resolve(null);
  runtimeGate.then(() => syncRuntime()).then(meta => {
    if (globalThis.serverPanelBootstrap?.validateRuntime(meta, contract) !== false) publishReady();
  }).catch(error => {
    dispatch('serverpanel:runtime-error', { error });
    globalThis.serverPanelBootstrap?.fail(error);
  });
})();
