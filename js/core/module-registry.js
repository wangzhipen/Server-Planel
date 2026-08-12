/** Panel module registry: metadata, route lookup, and duplicate protection. */
(function (root) {
  const modules = new Map();

  function normalizeModule(input) {
    if (!input || typeof input !== 'object') throw new TypeError('Panel module must be an object');
    const id = String(input.id || '').trim();
    const route = String(input.route || id).trim();
    if (!/^[a-z0-9-]+$/.test(id) || !/^[a-z0-9-]+$/.test(route)) throw new Error('Invalid panel module id or route');
    if (typeof input.mount !== 'function' || typeof input.unmount !== 'function') throw new Error(`Panel module ${id} requires mount and unmount`);
    return Object.freeze({
      order: 0,
      hostScoped: false,
      showInNavigation: true,
      navGroup: 'operations',
      icon: '',
      panelId: `panel-${route}`,
      ...input,
      id,
      route,
    });
  }

  const api = {
    register(input) {
      const module = normalizeModule(input);
      if (modules.has(module.id)) throw new Error(`Panel module already registered: ${module.id}`);
      if ([...modules.values()].some(item => item.route === module.route)) throw new Error(`Panel route already registered: ${module.route}`);
      modules.set(module.id, module);
      return module;
    },
    get(id) { return modules.get(String(id || '')) || null; },
    byRoute(route) { return [...modules.values()].find(item => item.route === String(route || '')) || null; },
    list() { return [...modules.values()].sort((a, b) => a.order - b.order || a.id.localeCompare(b.id)); },
    navigation() { return api.list().filter(module => module.showInNavigation); },
    clearForTests() { modules.clear(); },
  };

  root.PanelModuleRegistry = api;
  root.registerPanelModule = api.register;
})(typeof window !== 'undefined' ? window : globalThis);
