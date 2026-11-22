// The AI browser's page hook (DA2): runs before every page's own scripts and
// tells the client what the page logs, which errors it throws and which of
// its requests fail, so the assistant can read them with browser_console.
// New windows open in the same view, which the assistant is driving.
(() => {
  if (window.__spAIHook) return;
  window.__spAIHook = true;
  const post = (level, text, source) => {
    try {
      window.chrome.webview.postMessage(JSON.stringify({ sp: "log", level, text: String(text).slice(0, 2000), source: String(source || location.href).slice(0, 300) }));
    } catch (_) { /* the view is going away */ }
  };
  const show = (value) => {
    if (value instanceof Error) return value.stack || value.message;
    if (typeof value === "string") return value;
    try { return JSON.stringify(value); } catch (_) { return String(value); }
  };
  for (const level of ["log", "info", "warn", "error", "debug"]) {
    const original = console[level];
    console[level] = function (...args) {
      post(level === "log" || level === "debug" ? "info" : level, args.map(show).join(" "));
      return original.apply(this, args);
    };
  }
  window.addEventListener("error", (event) => {
    const target = event.target;
    if (target && target !== window && (target.src || target.href)) {
      post("error", "failed to load " + (target.tagName || "").toLowerCase() + ": " + (target.src || target.href));
      return;
    }
    post("error", (event.error && event.error.stack) || event.message, event.filename ? event.filename + ":" + event.lineno : "");
  }, true);
  window.addEventListener("unhandledrejection", (event) => post("error", "unhandled rejection: " + show(event.reason)));
  const originalFetch = window.fetch;
  if (originalFetch) {
    window.fetch = function (input, init) {
      const address = typeof input === "string" ? input : (input && input.url) || "";
      const method = (init && init.method) || (input && input.method) || "GET";
      return originalFetch.apply(this, arguments).then((response) => {
        if (response.status >= 400) post("network", method + " " + address + " → " + response.status);
        return response;
      }, (error) => {
        post("network", method + " " + address + " failed: " + show(error));
        throw error;
      });
    };
  }
  const open = XMLHttpRequest.prototype.open;
  const send = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.open = function (method, address) {
    this.__spRequest = method + " " + address;
    return open.apply(this, arguments);
  };
  XMLHttpRequest.prototype.send = function () {
    this.addEventListener("loadend", () => {
      if (this.status >= 400) post("network", this.__spRequest + " → " + this.status);
      else if (this.status === 0) post("network", this.__spRequest + " failed");
    });
    return send.apply(this, arguments);
  };
  window.alert = (message) => post("info", "alert: " + show(message));
  window.confirm = (message) => { post("info", "confirm (answered OK): " + show(message)); return true; };
  window.prompt = (message, value) => { post("info", "prompt (answered with its default): " + show(message)); return value === undefined ? "" : value; };
  window.open = function (address) {
    if (address) location.href = new URL(address, location.href).href;
    return null;
  };
  document.addEventListener("click", (event) => {
    const link = event.target && event.target.closest && event.target.closest("a[target]");
    if (link && link.target !== "_self") link.target = "_self";
  }, true);
})();
