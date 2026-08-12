/** Registry-driven panel navigation that keeps route metadata as the canonical menu source. */
(function (root) {
  let initialized = false;
  function container() { return typeof $ === 'function' ? $('#panelNavigation') : root.document?.querySelector('#panelNavigation') || null; }
  function render() {
    const target = container();
    if (!target || !root.PanelModuleRegistry) return;
    const modules = root.PanelModuleRegistry.navigation();
    const escape = typeof escapeHtml === 'function' ? escapeHtml : value => String(value || '');
    target.innerHTML = modules.map(module => `<button class="tab" type="button" data-tab="${escape(module.route)}" title="${escape(module.title)}"><span class="tab-icon" data-ui-icon="${escape(module.icon)}" aria-hidden="true"></span><span>${escape(module.title)}</span></button>`).join('');
    if (typeof hydrateUiIcons === 'function') hydrateUiIcons(target);
    target.querySelectorAll('[data-tab]').forEach(button => button.addEventListener('click', () => root.PanelRouter?.navigate(button.dataset.tab)));
    api.setActive(root.PanelRouter?.current?.()?.route || 'connect');
  }
  const api = {
    init() { if (initialized) return api; initialized = true; render(); return api; },
    render,
    setActive(route) { container()?.querySelectorAll('.tab').forEach(item => item.classList.toggle('active', item.dataset.tab === route)); },
  };
  root.PanelNavigation = api;
})(typeof window !== 'undefined' ? window : globalThis);
