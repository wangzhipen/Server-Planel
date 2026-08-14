/** Built-in panel registrations and lifecycle adapters for existing feature pages. */
(function (root) {
  const call = (name, ...args) => typeof root[name] === 'function' ? root[name](...args) : undefined;
  const adapters = {
    connect: { mount: () => { call('renderHostList'); const host = root.HostContext?.getCurrentHost?.(); if (host?.connectionMode === 'agent') root.AgentStatusPolling?.start?.(host.id); }, unmount: () => root.AgentStatusPolling?.stop?.() },
    upload: { mount: () => { call('updateUploadAvailability'); return typeof TransferCenter !== 'undefined' ? TransferCenter.load() : undefined; }, unmount: () => typeof TransferCenter !== 'undefined' ? TransferCenter.deactivate() : undefined },
    terminal: { mount: () => root.requestAnimationFrame?.(() => root.TerminalTabs?.active?.()?.fitAddon?.fit()) },
    software: { mount: () => { call('loadSoftwareCatalog'); call('activateSoftwareTaskPolling'); }, unmount: () => call('deactivateSoftwareTaskPolling') },
    files: { mount: () => call('loadFileList', typeof AppState !== 'undefined' ? AppState.fileListDir || '' : '') },
    monitor: { mount: () => call('activateMonitorPolling'), unmount: () => call('deactivateMonitorPolling') },
    operations: { mount: () => { call('populateHostOperationsHosts'); return call('loadHostOperations'); } },
    logs: { mount: () => call('loadLogs') },
    settings: { mount: () => call('loadSettings') },
    admin: { mount: () => call('loadAdminConsole') },
    alerts: { mount: () => call('loadAlerting') },
    tasks: { mount: () => call('loadSoftwareTasks') },
    transfers: { mount: () => typeof TransferCenter !== 'undefined' ? TransferCenter.activate() : undefined, unmount: () => typeof TransferCenter !== 'undefined' ? TransferCenter.deactivate() : undefined },
    ai: { mount: () => { root.AIAssistantWidget?.open?.(); root.AIAssistantWidget?.refreshContext?.(); }, unmount: () => root.AIAssistantWidget?.close?.() },
  };
  const definitions = [
    ['connect', '服务器', 'server', 'servers', false, 'connect'],
    ['terminal', '终端', 'terminal', 'operations', true, 'terminal'],
    ['monitor', '监控', 'chart', 'operations', true, 'monitor'],
    ['files', '文件', 'folder', 'operations', true, 'files'],
    ['upload', '上传', 'upload', 'tasks', true, 'upload'],
    ['software', '软件', 'package', 'applications', true, 'software'],
    ['operations', '主机操作', 'activity', 'operations', true, 'operations'],
    ['tasks', '软件任务', 'layers', 'tasks', false, 'software'],
    ['transfers', '传输中心', 'layers', 'tasks', false, 'admin'],
    ['alerts', '告警', 'alert', 'operations', false, 'monitor'],
    ['logs', '审计日志', 'log', 'administration', false, 'logs'],
    ['ai', 'AI 助手', 'bolt', 'administration', false, 'settings'],
    ['settings', '设置', 'settings', 'administration', false, 'settings'],
    ['admin', '后台', 'shield', 'administration', false, 'admin'],
  ];
  const primaryNavigation = ['connect', 'terminal', 'monitor', 'files', 'upload', 'software', 'operations', 'logs', 'settings'];
  function registerBuiltIns() {
    if (root.__panelModulesRegistered) return;
    root.__panelModulesRegistered = true;
    definitions.forEach(([id, title, icon, navGroup, hostScoped, panelRoute], order) => {
      const adapter = adapters[id] || {};
      root.registerPanelModule({ id, title, icon, route: id, panelId: `panel-${panelRoute}`, navGroup, order, hostScoped, showInNavigation: primaryNavigation.includes(id), mount: adapter.mount || (() => {}), unmount: adapter.unmount || (() => {}) });
    });
  }
  root.initPanelFramework = function () { registerBuiltIns(); root.HostContext?.init?.(); root.PanelRouter?.init?.(); root.PanelHostSelector?.init?.(); root.PanelNavigation?.init?.(); };
})(typeof window !== 'undefined' ? window : globalThis);
