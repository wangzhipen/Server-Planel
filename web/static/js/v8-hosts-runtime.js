// V8 generated-client consumer. It adds an observable contract marker to the
// existing Host workspace without changing the V7 UI structure.
(function (root) {
  function refreshV8HostContract() {
    var target = document.querySelector("[data-v4-connect]");
    if (!target || !root.SERVER_PANEL_V8_API) return;
    root.SERVER_PANEL_V8_API.listHosts().then(function (payload) {
      var hosts = payload && Array.isArray(payload.hosts) ? payload.hosts : [];
      target.setAttribute("data-v8-host-count", String(hosts.length));
      target.setAttribute("data-v8-contract-hash", root.SERVER_PANEL_V8_API.contractHash);
    }).catch(function () {
      target.setAttribute("data-v8-host-count", "unavailable");
    });
  }
  if (document.readyState === "loading") {
    document.addEventListener("DOMContentLoaded", refreshV8HostContract);
  } else {
    refreshV8HostContract();
  }
})(globalThis);
