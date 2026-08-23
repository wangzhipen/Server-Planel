(() => {
  const root = document.querySelector('[data-v72-updates]');
  if (!root || !globalThis.serverPanelApi) return;
  const set = (selector, value) => { const node = root.querySelector(selector); if (node) node.textContent = value || '-'; };
  const addHashCards = () => {
    const grid = root.querySelector('.stats-grid');
    if (!grid || grid.dataset.hashCards === 'true') return;
    grid.dataset.hashCards = 'true';
    for (const [label, selector] of [['Frontend Hash', 'frontendHash'], ['Contract Hash', 'contractHash']]) {
      const card = document.createElement('div');
      card.className = 'stat-card';
      const caption = document.createElement('small');
      caption.textContent = label;
      const value = document.createElement('strong');
      value.dataset.updatesHash = selector;
      value.textContent = '-';
      card.append(caption, value);
      grid.appendChild(card);
    }
  };
  const load = async () => {
    try {
      addHashCards();
      const body = await serverPanelApi.get('updates.current');
      const update = body.update || {};
      set('[data-updates-current]', update.currentVersion);
      set('[data-updates-latest]', update.latestVersion);
      set('[data-updates-commit]', update.commit);
      set('[data-updates-agent]', update.agentVersion);
      set('[data-updates-hash="frontendHash"]', update.frontendHash);
      set('[data-updates-hash="contractHash"]', update.contractHash);
      set('[data-updates-status]', update.available ? '发现可用版本，请使用受控升级工具。' : '当前已是最新已安装版本。');
    } catch { set('[data-updates-status]', '更新信息暂不可用'); }
  };
  root.querySelector('[data-updates-check]')?.addEventListener('click', load);
  root.querySelectorAll('[data-updates-action]').forEach(button => button.addEventListener('click', async () => {
    const action = button.dataset.updatesAction;
    try { await serverPanelApi.post('updates.action', {}, { action }); } catch (error) { set('[data-updates-status]', error.message || '请使用 deploy/upgrade.sh'); }
  }));
  load();
})();
