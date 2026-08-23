/**
 * Host Operations V4 runtime.
 *
 * Visual contract: the page renders the formal index.html host-operations
 * card (four tabs, toolbar/table/pagination panes). V4 only exposes the
 * imperative Go OperationService execution endpoint
 * (POST /api/v4/hosts/{hostId}/{operations|services|processes|ports}), so
 * this runtime handles client-side tab switching, toolbar filters, and
 * pagination over locally known rows, and routes every execution control to
 * that endpoint. There are no structured list APIs in V4, so table bodies
 * keep their honest empty state and never render fabricated rows.
 */
(() => {
  const root = document.querySelector('[data-v4-operations]');
  if (!root) return;

  const hostId = root.dataset.hostId || '';
  const TABS = ['overview', 'services', 'processes', 'ports'];
  const TYPE_LABEL = { services: 'Service', processes: 'Process', ports: 'Port' };
  const TABLE_COLS = { services: 5, processes: 6, ports: 5 };
  const ACTION_LABELS = {
    get: '加载', list: '列表', status: '查询状态', logs: '查看日志',
    start: '启动', stop: '停止', restart: '重启', reload: '重新加载',
    terminate: '终止', connections: '查询连接',
  };

  const state = {
    active: TABS.includes(root.dataset.area) ? root.dataset.area : 'overview',
    busy: false,
    rows: { services: [], processes: [], ports: [] },
    page: { services: 1, processes: 1, ports: 1 },
    pageSize: { services: 20, processes: 20, ports: 20 },
  };

  const stateBar = root.querySelector('[data-operation-state]');
  const statusBadge = root.querySelector('[data-operation-status]');
  const subtitle = root.querySelector('#hostOperationsStatus');

  const escapeHtml = (value) => String(value === null || value === undefined ? '' : value)
    .replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const paneFor = (area) => root.querySelector(`[data-host-operations-pane="${area}"]`);
  const tbodyFor = (type) => root.querySelector(`#hostOperations${type === 'services' ? 'Services' : type === 'processes' ? 'Processes' : 'Ports'}`);
  const setBadge = (text) => { if (statusBadge) statusBadge.textContent = text; };
  const setSubtitle = (text) => { if (subtitle && text) subtitle.textContent = text; };
  const setStateBar = (message, type = '') => {
    if (!stateBar) return;
    stateBar.className = type ? `host-operations-state ${type}` : 'host-operations-state';
    stateBar.textContent = message || '';
    stateBar.hidden = !message;
  };
  const setBusy = (busy) => {
    state.busy = busy;
    root.querySelectorAll('[data-operation-run], [data-operation-refresh]').forEach((button) => { button.disabled = busy; });
  };

  /* ---------------- Tab switching (client-side, no reload) ---------------- */
  const activateTab = (area) => {
    if (!TABS.includes(area)) return;
    state.active = area;
    root.querySelectorAll('[data-host-operations-tab]').forEach((button) => {
      const active = button.dataset.hostOperationsTab === area;
      button.classList.toggle('active', active);
      button.setAttribute('aria-selected', String(active));
    });
    root.querySelectorAll('[data-host-operations-pane]').forEach((pane) => {
      pane.classList.toggle('active', pane.dataset.hostOperationsPane === area);
    });
  };

  /* ---------------- Tables and client-side pagination ---------------- */
  const emptyHintFor = (type) => {
    if (hostId) {
      return { services: '暂无服务数据。', processes: '暂无进程数据。', ports: '暂无端口或连接数据。' }[type];
    }
    return { services: '选择主机后加载服务。', processes: '选择主机后加载进程。', ports: '选择主机后加载端口。' }[type];
  };

  const renderEmpty = (type, message) => {
    const body = tbodyFor(type);
    if (body) body.innerHTML = `<tr><td colspan="${TABLE_COLS[type]}" class="empty-hint">${escapeHtml(message || emptyHintFor(type))}</td></tr>`;
  };

  const filteredRows = (type) => {
    const rows = state.rows[type] || [];
    const query = String(root.querySelector(`#hostOperations${TYPE_LABEL[type]}Search`)?.value || '').trim().toLowerCase();
    if (!query) return rows;
    return rows.filter((row) => Object.values(row).join(' ').toLowerCase().includes(query));
  };

  const renderTable = (type) => {
    const filtered = filteredRows(type);
    const pageSize = state.pageSize[type] || 20;
    const pages = Math.max(1, Math.ceil(filtered.length / pageSize));
    state.page[type] = Math.min(Math.max(1, state.page[type]), pages);
    const info = root.querySelector(`#hostOperations${TYPE_LABEL[type]}PageInfo`);
    if (info) info.textContent = `第 ${state.page[type]} / ${pages} 页 · 共 ${filtered.length} 条`;
    const prev = root.querySelector(`[data-host-operations-page="${type}-prev"]`);
    const next = root.querySelector(`[data-host-operations-page="${type}-next"]`);
    if (prev) prev.disabled = state.page[type] <= 1;
    if (next) next.disabled = state.page[type] >= pages;
    const rows = filtered.slice((state.page[type] - 1) * pageSize, state.page[type] * pageSize);
    if (!rows.length) {
      // V4 has no structured list API for this pane; never fabricate rows.
      renderEmpty(type, state.rows[type].length ? '未找到匹配记录。' : emptyHintFor(type));
    }
  };

  /* ---------------- Execution against the V4 OperationService ---------------- */
  const isMutating = (area, action) => (
    (area === 'services' && ['start', 'stop', 'restart', 'reload'].includes(action))
    || (area === 'processes' && action === 'terminate')
  );

  const paneRequest = (area) => {
    const pane = paneFor(area);
    if (!pane) return null;
    let action = String(pane.querySelector('[data-operation-action]')?.value || '').trim().toLowerCase();
    if (area === 'overview' && !action) action = 'get';
    if (area === 'ports' && action === 'listen') action = 'list';
    if (!action) action = 'list';
    return {
      action,
      name: String(pane.querySelector('[data-operation-name]')?.value || '').trim(),
      pid: Number(pane.querySelector('[data-operation-pid]')?.value || 0),
    };
  };

  const runOperation = async (area) => {
    if (state.busy) return;
    if (!hostId) {
      setSubtitle('请选择已启用主机');
      setStateBar('请先在顶部选择一台已授权主机，再执行主机操作。', 'error');
      return;
    }
    const request = paneRequest(area);
    if (!request) return;
    const { action, name, pid } = request;
    if (area === 'services' && action !== 'list' && !name) {
      setStateBar('请先在工具栏填写服务名，再执行状态、日志或启停操作。', 'error');
      return;
    }
    if (area === 'processes' && action === 'terminate' && (!Number.isInteger(pid) || pid < 1)) {
      setStateBar('受控终止需要有效的 PID，请先在工具栏填写。', 'error');
      return;
    }
    if (isMutating(area, action) && !window.confirm(area === 'services'
      ? `确定${ACTION_LABELS[action] || action}服务 ${name}？此操作可能中断正在运行的业务。`
      : `确定终止进程 PID ${pid}？系统将发送正常终止信号，仍可能导致业务中断。`)) {
      setStateBar(`已取消${ACTION_LABELS[action] || action}操作。`, '');
      return;
    }
    setBusy(true);
    setBadge('执行中');
    setSubtitle('正在执行主机操作...');
    setStateBar(`正在执行 ${ACTION_LABELS[action] || action}（${area} / ${action}）...`, '');
    const output = paneFor(area)?.querySelector('[data-operation-output]');
    try {
      const response = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/${encodeURIComponent(area === 'overview' ? 'operations' : area)}`, {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          area: area === 'overview' ? 'overview' : area,
          action,
          name,
          pid,
          confirm: isMutating(area, action),
        }),
      });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || `操作失败（HTTP ${response.status}）`);
      const result = body.result || {};
      const text = result.output || result.Output || '操作完成，但没有返回输出。';
      if (output) { output.textContent = text; output.hidden = false; }
      setBadge('完成');
      setSubtitle('操作已完成，输出已刷新。');
      setStateBar('', '');
    } catch (error) {
      const message = error?.message || '主机操作执行失败。';
      if (output) { output.textContent = message; output.hidden = false; }
      setBadge('失败');
      setSubtitle('操作执行失败');
      setStateBar(message, 'error');
    } finally {
      setBusy(false);
    }
  };

  /* ---------------- Bindings ---------------- */
  root.querySelectorAll('[data-host-operations-tab]').forEach((button) => {
    button.addEventListener('click', () => activateTab(button.dataset.hostOperationsTab));
  });

  root.querySelectorAll('[data-host-operations-pane]').forEach((pane) => {
    const area = pane.dataset.hostOperationsPane;
    pane.querySelector('[data-operation-run]')?.addEventListener('click', () => runOperation(area));
    pane.querySelector('[data-operation-clear]')?.addEventListener('click', () => {
      const output = pane.querySelector('[data-operation-output]');
      if (output) { output.textContent = ''; output.hidden = true; }
      setBadge('就绪');
      setStateBar('', '');
    });
  });

  // The heading refresh button re-runs the active pane's current action.
  root.querySelector('[data-operation-refresh]')?.addEventListener('click', () => runOperation(state.active));

  // Toolbar search/filter/sort/view controls: V4 keeps no structured rows, so
  // they re-render the (empty) table and pagination without fabricating data.
  TABS.filter((area) => area !== 'overview').forEach((type) => {
    const label = TYPE_LABEL[type];
    root.querySelector(`#hostOperations${label}Search`)?.addEventListener('input', () => { state.page[type] = 1; renderTable(type); });
    root.querySelector(`#hostOperations${label}PageSize`)?.addEventListener('change', (event) => {
      state.pageSize[type] = Number(event.target.value) || 20;
      state.page[type] = 1;
      renderTable(type);
    });
  });
  ['hostOperationsServiceStatus', 'hostOperationsProcessSort', 'hostOperationsPortView'].forEach((id) => {
    root.querySelector(`#${id}`)?.addEventListener('change', () => {
      const type = id.includes('Service') ? 'services' : id.includes('Process') ? 'processes' : 'ports';
      state.page[type] = 1;
      renderTable(type);
    });
  });
  root.querySelectorAll('[data-host-operations-page]').forEach((button) => {
    button.addEventListener('click', () => {
      const [type, direction] = String(button.dataset.hostOperationsPage || '').split('-');
      if (!state.page[type]) return;
      state.page[type] += direction === 'next' ? 1 : -1;
      renderTable(type);
    });
  });

  // Row action delegation (matches the formal data-host-operation contract).
  // V4 renders no data rows because it has no structured list API, but the
  // wiring stays live for any future row buttons.
  root.addEventListener('click', (event) => {
    const button = event.target.closest('[data-host-operation]');
    if (!button || state.busy) return;
    const value = button.dataset.hostOperationValue || '';
    const operation = button.dataset.hostOperation;
    if (operation && operation.startsWith('service-')) {
      const pane = paneFor('services');
      const action = operation.replace('service-', '');
      const nameInput = pane?.querySelector('[data-operation-name]');
      const actionSelect = pane?.querySelector('[data-operation-action]');
      if (nameInput && value) nameInput.value = value;
      if (actionSelect && action) actionSelect.value = action;
      activateTab('services');
      runOperation('services');
      return;
    }
    if (operation === 'process-terminate') {
      const pane = paneFor('processes');
      const pid = Number(String(value).split(':')[0]);
      const pidInput = pane?.querySelector('[data-operation-pid]');
      const actionSelect = pane?.querySelector('[data-operation-action]');
      if (pidInput && Number.isInteger(pid) && pid > 0) pidInput.value = pid;
      if (actionSelect) actionSelect.value = 'terminate';
      activateTab('processes');
      runOperation('processes');
    }
  });

  /* ---------------- Init ---------------- */
  activateTab(state.active);
  Object.keys(state.rows).forEach((type) => renderTable(type));
})();
