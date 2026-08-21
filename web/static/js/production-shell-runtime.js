// UI-only behavior for the production Server Panel shell. Authentication,
// authorization, selected Host, and all runtime data remain Go-owned.
(() => {
  const root = document.documentElement;
  const preference = 'panel_theme';
  const savedTheme = localStorage.getItem(preference);
  const initialTheme = savedTheme || (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark');
  const applyTheme = theme => {
    root.setAttribute('data-theme', theme);
    const toggle = document.querySelector('#themeToggle');
    if (toggle) toggle.textContent = theme === 'dark' ? '☀️' : '🌙';
  };
  applyTheme(initialTheme);
  document.querySelector('#themeToggle')?.addEventListener('click', () => {
    const next = root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
    localStorage.setItem(preference, next);
    applyTheme(next);
  });

  document.querySelectorAll('[data-connection-mode]').forEach(button => button.addEventListener('click', () => {
    const agent = button.dataset.connectionMode === 'agent';
    document.querySelectorAll('[data-connection-mode]').forEach(item => item.classList.toggle('active', item === button));
    document.querySelector('[data-direct-connection]')?.toggleAttribute('hidden', agent);
    document.querySelector('[data-agent-connection]')?.toggleAttribute('hidden', !agent);
  }));

  const assistant = document.querySelector('#aiAssistant');
  document.querySelector('#aiLauncher')?.addEventListener('click', () => assistant?.classList.add('open'));
  document.querySelector('#btnCloseAi')?.addEventListener('click', () => assistant?.classList.remove('open'));
  const version = document.querySelector('#panelVersion');
  if (version) {
    const meta = document.querySelector('meta[name="panel-app-version"]');
    version.textContent = meta?.content || 'V4';
    fetch('/health', { credentials: 'same-origin' }).then(response => response.ok ? response.json() : null).then(body => {
      if (body?.version) version.textContent = body.version;
    }).catch(() => {});
  }
  globalThis.hydrateUiIcons?.(document);
})();
