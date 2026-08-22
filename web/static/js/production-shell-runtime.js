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
    serverPanelApi.fetch('/health', { credentials: 'same-origin' }).then(response => response.ok ? response.json() : null).then(body => {
      if (body?.version) version.textContent = body.version;
    }).catch(() => {});
  }
  globalThis.hydrateUiIcons?.(document);

  // Dashboard detail facts are fetched through the Go-owned contract and
  // rendered as a supplemental card so host switches cannot leave stale
  // browser state behind.  Values are inserted as text, never as HTML.
  if (location.pathname === '/dashboard' && globalThis.serverPanelApi) {
    globalThis.serverPanelApi.get('dashboard.snapshot').then(body => {
      const snapshot = body.snapshot || body.dashboard || body;
      const hosts = Array.isArray(snapshot.hostDetails) ? snapshot.hostDetails : [];
      const panel = document.querySelector('#panel-dashboard');
      if (!panel || !hosts.length || panel.querySelector('[data-dashboard-host-facts]')) return;
      const section = document.createElement('section');
      section.className = 'card';
      section.dataset.dashboardHostFacts = 'true';
      const heading = document.createElement('div');
      heading.className = 'panel-heading';
      const title = document.createElement('h2');
      title.textContent = '主机详细指标';
      const subtitle = document.createElement('p');
      subtitle.className = 'panel-subtitle';
      subtitle.textContent = 'OS、内核、运行时间、负载、Docker、网站、数据库与运行服务';
      heading.append(title, subtitle);
      const wrap = document.createElement('div');
      wrap.className = 'table-wrap';
      const table = document.createElement('table');
      table.className = 'table';
      const headers = ['主机', 'OS / 内核', 'Uptime / Load', 'Network', 'Docker', '网站 / 数据库', '运行服务'];
      const thead = document.createElement('thead');
      const headerRow = document.createElement('tr');
      headers.forEach(label => { const cell = document.createElement('th'); cell.textContent = label; headerRow.appendChild(cell); });
      thead.appendChild(headerRow);
      const tbody = document.createElement('tbody');
      hosts.forEach(host => {
        const row = document.createElement('tr');
        [host.name, `${host.os || '-'} / ${host.kernel || '-'}`, `${host.uptime || '-'} / ${host.load ?? '-'}`, `${host.network ?? 0}`, host.docker || 'unsupported', `${host.websiteCount ?? 0} / ${host.databaseCount ?? 0}`, `${host.runningServices ?? 0}`].forEach(value => { const cell = document.createElement('td'); cell.textContent = String(value); row.appendChild(cell); });
        tbody.appendChild(row);
      });
      table.append(thead, tbody);
      wrap.appendChild(table);
      section.append(heading, wrap);
      panel.appendChild(section);
    }).catch(() => {});
  }
})();
