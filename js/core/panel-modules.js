/** Built-in panel module metadata and compatibility mounts for existing pages. */
(function (root) {
  const noop = () => {};
  const refresh = {
    connect: noop,
    upload: noop,
    terminal: () => root.requestAnimationFrame?.(() => root.TerminalTabs?.active?.()?.fitAddon?.fit()),
    files: () => root.loadFileList?.(),
    software: () => root.loadSoftwareCatalog?.(),
    monitor: noop,
    operations: () => { root.populateHostOperationsHosts?.(); root.loadHostOperations?.(); },
    logs: noop,
    settings: noop,
    admin: noop,
  };
  const titles = { connect: '服务器', upload: '上传', terminal: '终端', software: '软件', files: '文件', monitor: '监控', operations: '服务', logs: '日志', settings: '设置', admin: '后台' };
  const icons = { connect: 'server', upload: 'upload', terminal: 'terminal', software: 'package', files: 'folder', monitor: 'chart', operations: 'activity', logs: 'log', settings: 'settings', admin: 'shield' };
  const hostScoped = new Set(['upload', 'terminal', 'files', 'monitor', 'operations', 'software']);
  function registerBuiltIns() {
    if (root.__panelModulesRegistered) return;
    root.__panelModulesRegistered = true;
    Object.keys(titles).forEach((route, order) => root.registerPanelModule({ id: route, title: titles[route], icon: icons[route], route, order, hostScoped: hostScoped.has(route), mount: () => refresh[route]?.(), unmount: noop }));
  }
  root.initPanelFramework = function () { registerBuiltIns(); root.HostContext?.init?.(); root.PanelRouter?.init?.(); root.PanelHostSelector?.init?.(); };
})(typeof window !== 'undefined' ? window : globalThis);
