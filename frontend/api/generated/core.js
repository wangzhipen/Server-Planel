// Code generated from frontend/contracts/core.yaml; DO NOT EDIT.
(function (root) {
  async function request(path, options) {
    options = options || {};
    var url = path;
    var query = options.query || {};
    var entries = Object.keys(query).filter(function (key) { return query[key] !== undefined && query[key] !== ""; }).map(function (key) { return encodeURIComponent(key) + "=" + encodeURIComponent(String(query[key])); });
    if (entries.length) url += (url.indexOf("?") === -1 ? "?" : "&") + entries.join("&");
    var headers = Object.assign({ Accept: "application/json" }, options.headers || {});
    var init = { credentials: "include", method: options.method || "GET", headers: headers, signal: options.signal };
    if (options.body !== undefined) { headers["Content-Type"] = "application/json"; init.body = JSON.stringify(options.body); }
    var response = await fetch(url, init);
    if (!response.ok) {
      var error = new Error("Core request failed: " + response.status);
      error.status = response.status;
      try { error.body = await response.json(); } catch (_) {}
      throw error;
    }
    if (response.status === 204) return null;
    return response.json();
  }
  function id(path, key, value) { return path.replace(key, encodeURIComponent(value)); }
  function json(path, method, payload, options) { return request(path, Object.assign({}, options || {}, { method: method, body: payload })); }
  var api = {
    getDashboard: function (options) { return request("/api/v4/dashboard", options); },
    listHosts: function (options) { return request("/api/v4/hosts", options); },
    getHost: function (hostId, options) { return request(id("/api/v4/hosts/{hostId}", "{hostId}", hostId), options); },
    createHost: function (payload, options) { return json("/api/v4/hosts", "POST", payload, options); },
    updateHost: function (hostId, payload, options) { return json(id("/api/v4/hosts/{hostId}", "{hostId}", hostId), "PATCH", payload, options); },
    deleteHost: function (hostId, options) { return request(id("/api/v4/hosts/{hostId}", "{hostId}", hostId), Object.assign({}, options || {}, { method: "DELETE" })); },
    getWorkspace: function (hostId, options) { return request(id("/api/v7/hosts/{hostId}/workspace", "{hostId}", hostId), options); },
    getMonitorCurrent: function (hostId, options) { return request(id("/api/v4/hosts/{hostId}/monitor/current", "{hostId}", hostId), options); },
    getMonitorHistory: function (hostId, range, options) { return request(id("/api/v4/hosts/{hostId}/monitor/history", "{hostId}", hostId), Object.assign({}, options || {}, { query: Object.assign({}, options && options.query || {}, { range: range }) })); },
    getAgent: function (hostId, options) { return request(id("/api/v4/hosts/{hostId}/agent", "{hostId}", hostId), options); },
    getInventory: function (hostId, options) { return request(id("/api/v4/hosts/{hostId}/inventory", "{hostId}", hostId), options); },
    refreshInventory: function (hostId, options) { return json(id("/api/v4/hosts/{hostId}/inventory", "{hostId}", hostId), "POST", {}, options); },
    runOperation: function (hostId, area, payload, options) { return json(id("/api/v4/hosts/{hostId}/{area}", "{hostId}", hostId).replace("{area}", encodeURIComponent(area)), "POST", payload, options); },
    listTasks: function (options) { return request("/api/v4/tasks", options); },
    getTask: function (taskId, options) { return request(id("/api/v4/tasks/{taskId}", "{taskId}", taskId), options); },
    getTaskLogs: function (taskId, options) { return request(id("/api/v4/tasks/{taskId}/logs", "{taskId}", taskId), options); },
    cancelTask: function (taskId, options) { return request(id("/api/v4/tasks/{taskId}/cancel", "{taskId}", taskId), Object.assign({}, options || {}, { method: "POST" })); },
    retryTask: function (taskId, options) { return request(id("/api/v4/tasks/{taskId}/retry", "{taskId}", taskId), Object.assign({}, options || {}, { method: "POST" })); },
    listTransfers: function (options) { return request("/api/v4/transfers", options); },
    createTransfer: function (payload, options) { return json("/api/v4/transfers", "POST", payload, options); },
    listSoftwareCatalog: function (options) { return request("/api/v4/software/catalog", options); },
    listInstalledSoftware: function (hostId, options) { return request("/api/v4/software/installed", Object.assign({}, options || {}, { query: Object.assign({}, options && options.query || {}, { hostId: hostId }) })); },
    listSoftwareTasks: function (options) { return request("/api/v4/software/tasks", options); },
    createSoftwareTask: function (payload, options) { return json("/api/v4/software/tasks", "POST", payload, options); },
    getSoftwareTask: function (taskId, options) { return request(id("/api/v4/software/tasks/{taskId}", "{taskId}", taskId), options); },
    getSoftwareTaskLogs: function (taskId, options) { return request(id("/api/v4/software/tasks/{taskId}/logs", "{taskId}", taskId), options); },
    listAudit: function (options) { return request("/api/v4/audit", options); },
    listUsers: function (options) { return request("/api/v4/users", options); },
    createUser: function (payload, options) { return json("/api/v4/users", "POST", payload, options); },
    updateUser: function (userId, payload, options) { return json(id("/api/v4/users/{userId}", "{userId}", userId), "PUT", payload, options); },
    deleteUser: function (userId, options) { return request(id("/api/v4/users/{userId}", "{userId}", userId), Object.assign({}, options || {}, { method: "DELETE" })); },
    listUserHosts: function (userId, options) { return request(id("/api/v4/users/{userId}/hosts", "{userId}", userId), options); },
    grantUserHost: function (userId, payload, options) { return json(id("/api/v4/users/{userId}/hosts", "{userId}", userId), "POST", payload, options); },
    revokeUserHost: function (userId, hostId, options) { return request(id(id("/api/v4/users/{userId}/hosts/{hostId}", "{userId}", userId), "{hostId}", hostId), Object.assign({}, options || {}, { method: "DELETE" })); },
    getSettings: function (options) { return request("/api/v4/settings/panel", options); },
    saveSettings: function (payload, options) { return json("/api/v4/settings/panel", "PUT", payload, options); },
    listBackups: function (options) { return request("/api/v4/backups", options); },
    createBackup: function (payload, options) { return json("/api/v4/backups", "POST", payload, options); },
    restoreBackup: function (backupId, options) { return request(id("/api/v4/backups/{backupId}/restore", "{backupId}", backupId), Object.assign({}, options || {}, { method: "POST" })); },
    listApps: function (options) { return request("/api/v4/apps/catalog", options); },
    getFeatures: function (options) { return request("/api/v7/features", options); },
    terminalURL: function (hostId, mode) { return (String(mode).toLowerCase() === "direct" ? "/ws/v4/terminal?hostId=" : "/ws/v4/agent?hostId=") + encodeURIComponent(hostId) + (String(mode).toLowerCase() === "direct" ? "" : "&purpose=shell"); },
    fileURL: function (hostId, mode) { return (String(mode).toLowerCase() === "direct" ? "/ws/v4/files?hostId=" : "/ws/v4/agent?hostId=") + encodeURIComponent(hostId) + (String(mode).toLowerCase() === "direct" ? "" : "&purpose=file"); },
    contractVersion: "v8.6"
  };
  root.SERVER_PANEL_CORE_API = Object.freeze(api);
})(globalThis);

export const SERVER_PANEL_CORE_API = globalThis.SERVER_PANEL_CORE_API;
