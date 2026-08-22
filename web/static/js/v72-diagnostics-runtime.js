(() => {
  const root = document.querySelector('[data-v72-diagnostics]');
  if (!root || !globalThis.serverPanelApi) return;
  const list = root.querySelector('[data-diagnostics-list]');
  const status = root.querySelector('[data-diagnostics-overall]');
  const count = root.querySelector('[data-diagnostics-count]');
  const load = async () => {
    status.textContent = '检查中';
    try {
      const body = await serverPanelApi.get('diagnostics.report');
      const report = body.report || {};
      status.textContent = report.overall || 'unknown';
      const checks = report.checks || [];
      count.textContent = String(checks.length);
      list.replaceChildren(...checks.map(item => {
        const row = document.createElement('tr');
        [item.name, item.status, item.detail, item.suggestion].forEach(value => {
          const cell = document.createElement('td'); cell.textContent = value || '-'; row.appendChild(cell);
        });
        return row;
      }));
    } catch (error) {
      status.textContent = error.status === 403 ? '无权限' : '不可用';
      list.innerHTML = '<tr><td colspan="4" class="empty-hint">无法读取诊断报告</td></tr>';
    }
  };
  root.querySelector('[data-diagnostics-refresh]')?.addEventListener('click', load);
  load();
})();
