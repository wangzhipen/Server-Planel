// One lightweight SSE client keeps long-lived pages aligned with a restarted
// backend. It intentionally does not own business state; page runtimes reload
// their data after the Go server publishes an event.
(() => {
  if (!globalThis.serverPanelApi) return;
  let source;
  let stopped = false;
  let retry = 500;
  let knownRuntime = null;
  const runtimeChanged = (previous, runtime) => Boolean(previous && runtime && (
    previous.serverVersion !== runtime.serverVersion
    || previous.buildCommit !== runtime.buildCommit
    || previous.frontendVersion !== runtime.frontendVersion
    || previous.apiContractHash !== runtime.apiContractHash
    || previous.frontendHash !== runtime.frontendHash
    || previous.featureManifestHash !== runtime.featureManifestHash
    || previous.mcpContractHash !== runtime.mcpContractHash
    || previous.providerCapabilityHash !== runtime.providerCapabilityHash
  ));
  const reconnect = () => {
    if (stopped) return;
    source?.close();
    source = new EventSource('/api/runtime/events', { withCredentials: true });
    source.onopen = () => { retry = 500; };
    const handle = event => {
      let detail = {};
      try { detail = JSON.parse(event.data); } catch {}
      globalThis.dispatchEvent(new CustomEvent('serverpanel:runtime-event', { detail }));
      if (detail.type === 'runtime.ready') {
        const runtime = detail.meta || {};
        const previous = knownRuntime;
        knownRuntime = runtime;
        if (runtimeChanged(previous, runtime)) {
          globalThis.serverPanelApi.syncRuntime(true).catch(() => {});
        }
      } else if (detail.type === 'runtime.version_changed' || detail.type === 'contract.changed' || detail.type === 'version_changed' || detail.type === 'contract_changed' || detail.type === 'feature_changed' || detail.type === 'permission_changed' || detail.type === 'agent_changed') {
        globalThis.serverPanelApi.syncRuntime(true).catch(() => {});
      } else if (detail.type !== 'runtime.ready') {
        globalThis.dispatchEvent(new CustomEvent('serverpanel:invalidate', { detail }));
      }
    };
    source.onmessage = handle;
    ['runtime.ready', 'runtime.version_changed', 'contract.changed', 'features.changed', 'permissions.changed', 'host.capabilities_changed', 'agent.changed', 'version_changed', 'contract_changed', 'feature_changed', 'permission_changed', 'agent_changed'].forEach(type => source.addEventListener(type, handle));
    source.onerror = () => {
      source?.close();
      setTimeout(reconnect, retry);
      retry = Math.min(retry * 2, 10000);
    };
  };
  ['runtime.ready', 'runtime.version_changed', 'contract.changed', 'features.changed', 'permissions.changed', 'host.capabilities_changed', 'agent.changed', 'version_changed', 'contract_changed', 'feature_changed', 'permission_changed', 'agent_changed'].forEach(type => {
    document.addEventListener(type, () => globalThis.serverPanelApi.syncRuntime(true).catch(() => {}));
  });
  globalThis.addEventListener('serverpanel:runtime-changed', () => globalThis.dispatchEvent(new CustomEvent('serverpanel:invalidate')));
  reconnect();
  globalThis.addEventListener('beforeunload', () => { stopped = true; source?.close(); });
})();
