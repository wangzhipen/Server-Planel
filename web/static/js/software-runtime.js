/**
 * Software workspace runtime for the V4 /software page.
 *
 * Renders the allowlisted catalog with the original Server Panel software
 * cards (icon / title / description / versions), search + category filtering,
 * pagination, the bundle configuration panel and the deployment task center
 * (status badges, log output, cancel). All state transitions stay owned by
 * the Go SoftwareService API under /api/v4/software/*.
 */
(() => {
  const root = document.querySelector('[data-v4-software]');
  if (!root || !globalThis.serverPanelApi) return;
  const $ = (selector) => root.querySelector(selector);
  const $$ = (selector) => [...root.querySelectorAll(selector)];
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const icon = (name) => (typeof uiIcon === 'function' ? uiIcon(name) : '');
  // Catalog icon names mapped onto the V4 semantic icon set.
  const CARD_ICONS = { web: 'server', runtime: 'terminal', database: 'save', cache: 'activity', queue: 'network', container: 'package', search: 'search' };

  // The unified shell wraps the page in <section class="panel active"
  // id="panel-software">; that element owns the two-column grid and the
  // software-details-open state.
  const panel = root.closest('.panel') || root.parentElement || root;

  const statusBadge = $('[data-software-status]');
  const message = $('[data-software-message]');
  const catalogGrid = $('[data-software-catalog]');
  const pagination = $('[data-software-pagination]');
  const searchInput = $('[data-software-search]');
  const categorySelect = $('[data-software-category]');
  const hostSelect = $('#softwareHost');
  const operationInput = $('#softwareOperation');
  const versionSelect = $('#softwareVersion');
  const targetInput = $('#softwareTarget');
  const installCard = $('#softwareInstallCard');
  const selectedTitle = $('#softwareSelectedTitle');
  const selectedDescription = $('#softwareSelectedDescription');
  const bundleConfig = $('#softwareBundleConfig');
  const bundleSelect = $('#softwareBundle');
  const bundleVersionSelect = $('#softwareBundleVersion');
  const bundleModules = $('#softwareBundleModules');
  const planOutput = $('[data-software-plan-output]');
  const singleVersionField = $('#softwareSingleVersionField');
  const taskFilter = $('[data-software-task-filter]');
  const taskList = $('[data-software-tasks]');
  const taskDetail = $('[data-software-detail]');
  const taskTitle = $('#softwareTaskTitle');
  const taskMeta = $('#softwareTaskMeta');
  const taskOutput = $('[data-software-logs]');
  const cancelButton = $('[data-task-cancel]');
  const installedList = $('[data-software-installed]');
  const installedStatus = $('[data-software-installed-status]');
  const preflightButton = $('[data-software-preflight]');
  const installButton = $('[data-software-submit]');
  const uninstallButton = $('[data-software-uninstall]');
  const upgradeButton = (() => {
    if (!uninstallButton?.parentElement) return null;
    const button = document.createElement('button');
    button.className = 'btn btn-secondary btn-sm icon-label';
    button.type = 'button';
    button.dataset.softwareUpgrade = 'true';
    button.textContent = '升级';
    uninstallButton.parentElement.insertBefore(button, uninstallButton);
    return button;
  })();

  const state = {
    catalog: [],
    bundles: [],
    page: 1,
    pageSize: 6,
    selectedSoftwareId: '',
    selectedBundleId: '',
    selectedTaskId: '',
    installedRequest: 0,
    submitting: false,
    detailTerminal: false,
  };

  const request = async (url, options = {}) => serverPanelApi.request(url, options);
  const postJSON = (url, payload) => request(url, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });

  const STATUS_LABELS = { pending: '等待中', running: '进行中', success: '已完成', failed: '失败', cancelled: '已取消' };
  const statusLabel = (value) => STATUS_LABELS[String(value || '').toLowerCase()] || value || '-';
  const versionLabel = (version) => (version === 'system' ? '发行版推荐版' : version);
  const bundleVersionLabel = (version) => ({ stable: '发行版稳定版', 'common-lts': '常用长期支持版', custom: '自定义模块版本' }[version] || version);
  const operationLabel = (value) => (value === 'uninstall' ? '卸载' : (value === 'upgrade' ? '升级' : '安装'));
  const terminalStatus = (value) => ['success', 'failed', 'cancelled'].includes(String(value || '').toLowerCase());
  const formatTaskTime = (value) => {
    if (!value) return '-';
    const date = new Date(value);
    return Number.isNaN(date.getTime()) ? String(value) : date.toLocaleString('zh-CN', { hour12: false });
  };
  const setMessage = (text) => { if (message) message.textContent = text || ''; };

  /* ----------------------------- catalog cards ----------------------------- */

  const products = () => [
    ...state.bundles.map((item) => ({ ...item, productKind: 'bundle' })),
    ...state.catalog.map((item) => ({ ...item, productKind: 'software' })),
  ];
  const cardIcon = (item) => (item.productKind === 'bundle'
    ? icon(item.ID === 'k3s-single' ? 'cloud' : 'layers')
    : icon(CARD_ICONS[item.Icon] || item.Icon));
  const cardVersionsLine = (item) => (item.productKind === 'bundle'
    ? `${(item.Components || []).length || 1} 个部署模块 · ${(item.Versions || []).length} 套版本配置 · 支持预检与验收`
    : `${(item.Versions || []).length} 个可选版本 · 推荐 ${escape(versionLabel(item.DefaultVersion))}`);

  const visibleProducts = () => {
    const keyword = (searchInput?.value || '').trim().toLowerCase();
    const category = categorySelect?.value || '';
    return products().filter((item) => {
      const text = `${item.Name} ${item.ID} ${item.Description} ${item.Category}`.toLowerCase();
      return (!keyword || text.includes(keyword)) && (!category || item.Category === category);
    });
  };

  const renderPagination = (total, totalPages) => {
    if (!pagination) return;
    pagination.hidden = total <= state.pageSize;
    if (pagination.hidden) { pagination.innerHTML = ''; return; }
    pagination.innerHTML = `<button class="btn btn-secondary btn-sm" type="button" data-software-page="prev"${state.page <= 1 ? ' disabled' : ''}>上一页</button><span>第 ${state.page} / ${totalPages} 页 · 共 ${total} 个软件</span><button class="btn btn-secondary btn-sm" type="button" data-software-page="next"${state.page >= totalPages ? ' disabled' : ''}>下一页</button>`;
  };

  const renderCatalog = () => {
    if (!catalogGrid) return;
    const visible = visibleProducts();
    const totalPages = Math.max(1, Math.ceil(visible.length / state.pageSize));
    state.page = Math.min(Math.max(1, state.page), totalPages);
    const start = (state.page - 1) * state.pageSize;
    const pageItems = visible.slice(start, start + state.pageSize);
    catalogGrid.innerHTML = pageItems.length ? pageItems.map((item) => {
      const selected = item.productKind === 'bundle' ? item.ID === state.selectedBundleId : item.ID === state.selectedSoftwareId;
      return `<button class="software-card${selected ? ' selected' : ''}" data-product-kind="${escape(item.productKind)}" data-software-id="${escape(item.ID)}" type="button" aria-pressed="${selected}"><span class="software-icon">${cardIcon(item)}</span><span class="software-card-content"><span class="software-card-title"><strong>${escape(item.Name)}</strong><small>${escape(item.Category)}</small></span><span class="software-card-description">${escape(item.Description)}</span><span class="software-card-versions">${cardVersionsLine(item)}</span></span></button>`;
    }).join('') : '<p class="empty-hint">没有匹配的软件</p>';
    renderPagination(visible.length, totalPages);
  };

  const loadCatalog = async () => {
    const [catalogBody, bundleBody] = await Promise.all([request('/api/v4/software/catalog'), request('/api/v4/software/bundles')]);
    state.catalog = catalogBody.software || [];
    state.bundles = bundleBody.bundles || [];
    if (bundleSelect) bundleSelect.innerHTML = state.bundles.map((item) => `<option value="${escape(item.ID)}">${escape(item.Name)}</option>`).join('');
    const categories = [...new Set([...state.bundles, ...state.catalog].map((item) => item.Category))];
    if (categorySelect) categorySelect.innerHTML = '<option value="">全部分类</option>' + categories.map((category) => `<option value="${escape(category)}">${escape(category)}</option>`).join('');
    renderCatalog();
    if (statusBadge) statusBadge.textContent = '目录已就绪';
    updateTopActions();
  };

  /* --------------------------- selection & config --------------------------- */

  const openWorkspace = () => {
    if (installCard) installCard.hidden = false;
    panel.classList.add('software-details-open');
  };

  const updateTopActions = () => {
    // Selecting a catalog card enables the top actions; the target host is
    // validated with a visible message when an action is clicked.
    const hasProduct = Boolean(state.selectedSoftwareId || state.selectedBundleId);
    [preflightButton, installButton, uninstallButton, upgradeButton].forEach((button) => { if (button) button.disabled = !hasProduct; });
  };

  const selectSoftware = (id) => {
    const item = state.catalog.find((entry) => entry.ID === id);
    if (!item) return;
    state.selectedSoftwareId = id;
    state.selectedBundleId = '';
    if (bundleSelect) bundleSelect.value = '';
    if (bundleConfig) bundleConfig.hidden = true;
    if (planOutput) planOutput.hidden = true;
    if (singleVersionField) singleVersionField.hidden = false;
    if (selectedTitle) selectedTitle.textContent = `安装 ${item.Name}`;
    if (selectedDescription) selectedDescription.textContent = item.Description;
    if (versionSelect) {
      versionSelect.disabled = false;
      versionSelect.innerHTML = (item.Versions || []).map((version) => `<option value="${escape(version)}"${version === item.DefaultVersion ? ' selected' : ''}>${escape(versionLabel(version))}${version === item.DefaultVersion ? '（推荐）' : ''}</option>`).join('');
    }
    openWorkspace();
    renderCatalog();
    updateTopActions();
  };

  const selectBundle = (id) => {
    const item = state.bundles.find((entry) => entry.ID === id);
    if (!item) return;
    state.selectedBundleId = id;
    state.selectedSoftwareId = '';
    if (bundleSelect) bundleSelect.value = id;
    if (bundleConfig) bundleConfig.hidden = false;
    if (singleVersionField) singleVersionField.hidden = true;
    if (planOutput) planOutput.hidden = true;
    if (selectedTitle) selectedTitle.textContent = `部署 ${item.Name}`;
    if (selectedDescription) selectedDescription.textContent = item.Description;
    if (bundleVersionSelect) {
      bundleVersionSelect.disabled = false;
      bundleVersionSelect.innerHTML = (item.Versions || []).map((version) => `<option value="${escape(version)}">${escape(bundleVersionLabel(version))}</option>`).join('');
    }
    renderBundleModules();
    openWorkspace();
    renderCatalog();
    updateTopActions();
  };

  const componentVersions = () => Object.fromEntries($$('[data-bundle-component]').map((select) => [select.dataset.bundleComponent, select.value]));

  const renderBundleModules = () => {
    if (!bundleModules || !bundleVersionSelect) return;
    const bundle = state.bundles.find((entry) => entry.ID === state.selectedBundleId);
    if (!bundle) { bundleModules.innerHTML = ''; return; }
    if (!bundleVersionSelect.value && (bundle.Versions || []).length) bundleVersionSelect.value = bundle.Versions[0];
    const profiles = bundle.Profiles || {};
    const profile = profiles[bundleVersionSelect.value] || profiles.stable || [];
    const previousValues = Object.fromEntries($$('[data-bundle-component]').map((select) => [select.dataset.bundleComponent, select.value]));
    const components = bundle.Components || [];
    bundleModules.innerHTML = components.length ? components.map((softwareId, index) => {
      const software = state.catalog.find((entry) => entry.ID === softwareId);
      const current = bundleVersionSelect.value === 'custom'
        ? (previousValues[softwareId] || (profiles.stable || [])[index] || software?.DefaultVersion || 'system')
        : (profile[index] || software?.DefaultVersion || 'system');
      return `<label class="software-bundle-module"><span>${escape(software?.Name || softwareId)}</span><select data-bundle-component="${escape(softwareId)}">${(software?.Versions || ['system']).map((entry) => `<option value="${escape(entry)}"${entry === current ? ' selected' : ''}>${escape(versionLabel(entry))}</option>`).join('')}</select></label>`;
    }).join('') : '<p class="software-directory-hint">K8s 单节点使用经完整性校验的固定版本 K3s 官方安装器。</p>';
  };

  const activateWorkspaceTab = (tab) => {
    const selected = tab === 'tasks' ? 'tasks' : 'configuration';
    $$('[data-software-workspace-tab]').forEach((button) => {
      const active = button.dataset.softwareWorkspaceTab === selected;
      button.classList.toggle('active', active);
      button.setAttribute('aria-selected', String(active));
    });
    $$('[data-software-workspace-pane]').forEach((pane) => pane.classList.toggle('active', pane.dataset.softwareWorkspacePane === selected));
  };

  /* ------------------------------- deployments ------------------------------ */

  const withBusy = async (button, busyLabel, action) => {
    if (!button) { await action(); return; }
    if (button.dataset.busy === 'true') return;
    const label = button.querySelector('span:last-child');
    const idleLabel = label ? label.textContent : '';
    button.dataset.busy = 'true';
    button.disabled = true;
    if (label && busyLabel) label.textContent = busyLabel;
    try { await action(); } finally {
      button.dataset.busy = 'false';
      button.disabled = false;
      if (label) label.textContent = idleLabel;
    }
  };

  const runPreflight = async (softwareId, version) => {
    if (!hostSelect?.value) { setMessage('请先选择目标服务器'); return; }
    setMessage('正在执行环境预检…');
    try {
      const body = await postJSON('/api/v4/software/preflight', { hostId: hostSelect?.value || '', softwareId: softwareId || '', version: version || '', targetDir: targetInput?.value || '' });
      const preflight = body.preflight || {};
      const list = preflight.software || [];
      if (preflight.available) {
        setMessage(softwareId
          ? `预检通过：${softwareId} ${versionLabel(version) || ''} 可部署${list.length ? `（受控软件 ${list.length} 个）` : ''}`
          : `预检通过：支持 ${list.length} 个受控软件${list.length ? `（${list.slice(0, 8).join('、')}${list.length > 8 ? ' 等' : ''}）` : ''}`);
      } else {
        setMessage(`预检未通过：${preflight.reason || '部署能力不可用'}`);
      }
    } catch (error) { setMessage(`预检失败：${error.message}`); }
  };

  const deploySingleSoftware = async (operation) => {
    if (!hostSelect?.value) { setMessage('请先选择目标服务器'); return; }
    if (!state.selectedSoftwareId) { setMessage('请先从目录选择软件'); openWorkspace(); return; }
    if (state.submitting) return;
    state.submitting = true;
    if (operationInput) operationInput.value = operation;
    const payload = { hostId: hostSelect.value, operation, softwareId: state.selectedSoftwareId, version: versionSelect?.value || '', targetDir: targetInput?.value || '' };
    setMessage(operation === 'uninstall' ? '正在创建卸载任务…' : '正在创建部署任务…');
    try {
      const created = await postJSON('/api/v4/software/tasks', payload);
      const taskId = created?.task?.ID || '';
      await request(`/api/v4/software/tasks/${encodeURIComponent(taskId)}/start`, { method: 'POST' });
      setMessage(operation === 'uninstall' ? '卸载任务已启动，正在跟踪执行日志…' : '部署任务已启动，正在跟踪执行日志…');
      activateWorkspaceTab('tasks');
      await loadTasks();
      if (taskId) await openTaskDetail(taskId);
    } catch (error) { setMessage(error.message); } finally { state.submitting = false; }
  };

  const deployBundle = async () => {
    if (!hostSelect?.value) { setMessage('请先选择目标服务器'); return; }
    const bundleId = bundleSelect?.value || state.selectedBundleId;
    if (!bundleId) { setMessage('请先选择架构方案'); openWorkspace(); return; }
    if (state.submitting) return;
    state.submitting = true;
    setMessage('正在提交 bundle 部署…');
    try {
      const body = await postJSON('/api/v4/software/bundles/deploy', { hostId: hostSelect.value, bundleId, version: bundleVersionSelect?.value || '', componentVersions: componentVersions(), targetDir: targetInput?.value || '' });
      const tasks = body.deployment?.tasks || [];
      setMessage(`已提交 ${tasks.length} 个顺序部署任务，正在跟踪执行日志…`);
      activateWorkspaceTab('tasks');
      await loadTasks();
      if (tasks[0]?.ID) await openTaskDetail(tasks[0].ID);
    } catch (error) { setMessage(error.message); } finally { state.submitting = false; }
  };

  const showBundlePlan = async () => {
    const bundleId = bundleSelect?.value || state.selectedBundleId;
    if (!bundleId) { setMessage('请先选择架构方案'); return; }
    if (!planOutput) return;
    setMessage('正在生成部署清单…');
    try {
      const body = await postJSON('/api/v4/software/bundles/plan', { bundleId, version: bundleVersionSelect?.value || '', componentVersions: componentVersions(), targetDir: targetInput?.value || '' });
      const plan = body.plan || {};
      const lines = [
        `${plan.Name || bundleId} ${plan.Version || ''}`.trim(),
        `部署方式：${plan.InstallMode || '-'}${plan.Source ? `（${plan.Source}）` : ''}`,
        `目标目录：${plan.TargetDir || '-'}`,
        `组件：${(plan.Steps || []).length ? plan.Steps.map((step) => `${step.softwareId} ${step.version}`).join(' → ') : '官方安装器'}`,
      ];
      if ((plan.HealthChecks || []).length) lines.push(`验收：${plan.HealthChecks.join('；')}`);
      if ((plan.Requires || []).length) lines.push(`前置条件：${plan.Requires.join('；')}`);
      planOutput.textContent = lines.join('\n');
      planOutput.hidden = false;
      setMessage('部署清单已生成');
    } catch (error) {
      planOutput.textContent = `清单生成失败：${error.message}`;
      planOutput.hidden = false;
      setMessage(`清单生成失败：${error.message}`);
    }
  };

  /* --------------------------------- tasks --------------------------------- */

  const renderTasks = (tasks) => {
    if (!taskList) return;
    taskList.innerHTML = tasks.length ? tasks.map((task) => {
      const statusKey = String(task.Status || '').toLowerCase();
      return `<button type="button" class="software-task-row${task.ID === state.selectedTaskId ? ' selected' : ''}" data-task-details="${escape(task.ID)}"><span class="software-task-status ${escape(statusKey)}">${escape(statusLabel(statusKey))}</span><span class="software-task-main"><strong>${escape(task.HostName)} · ${escape(task.Software)} ${escape(task.Version)}</strong><small>${escape(operationLabel(task.Operation))} · ${escape(task.Phase || '-')} · ${escape(task.Progress ?? 0)}% · ${escape(formatTaskTime(task.CreatedAt))}</small></span></button>`;
    }).join('') : '<p class="empty-hint">暂无软件部署任务。选择软件后创建任务，刷新页面后仍可继续查看进度。</p>';
  };

  const loadTasks = async () => {
    const status = taskFilter?.value || '';
    const body = await request(`/api/v4/software/tasks?limit=50${status ? `&status=${encodeURIComponent(status)}` : ''}`);
    renderTasks(body.tasks || []);
  };

  const renderTaskDetail = (body) => {
    const task = body.task || {};
    const statusKey = String(task.Status || '').toLowerCase();
    state.detailTerminal = terminalStatus(task.Status);
    if (taskDetail) taskDetail.hidden = false;
    if (taskTitle) taskTitle.textContent = `${task.HostName || ''} · ${task.Software || ''} ${task.Version || ''}`.trim();
    if (taskMeta) taskMeta.innerHTML = `<span class="software-task-status ${escape(statusKey)}">${escape(statusLabel(statusKey))}</span>${escape(operationLabel(task.Operation))} · ${escape(task.Phase || '-')} · 进度 ${task.Progress ?? 0}% · 创建于 ${escape(formatTaskTime(task.CreatedAt))}`;
    if (cancelButton) {
      cancelButton.dataset.taskCancel = task.ID || state.selectedTaskId;
      cancelButton.hidden = terminalStatus(task.Status);
    }
    if (taskOutput) {
      const lines = (body.logs || []).map((log) => `[${log.stream || 'stdout'}] ${log.message ?? ''}`);
      if (statusKey === 'failed' && task.ErrorMessage) lines.push(`[panel] 任务失败：${task.ErrorMessage}`);
      taskOutput.textContent = lines.join('\n') || '暂无日志';
      taskOutput.scrollTop = taskOutput.scrollHeight;
    }
  };

  const openTaskDetail = async (taskId) => {
    state.selectedTaskId = taskId;
    state.detailTerminal = false;
    try {
      const body = await request(`/api/v4/software/tasks/${encodeURIComponent(taskId)}/logs?limit=200`);
      if (state.selectedTaskId !== taskId) return;
      renderTaskDetail(body);
    } catch (error) {
      if (state.selectedTaskId !== taskId) return;
      setMessage(`任务详情加载失败：${error.message}`);
      if (taskDetail) taskDetail.hidden = false;
      if (taskTitle) taskTitle.textContent = `任务 ${taskId}`;
      if (taskMeta) taskMeta.textContent = '详情加载失败';
      if (taskOutput) taskOutput.textContent = `任务详情加载失败：${error.message}`;
    }
  };

  const refreshOpenDetail = async () => {
    // Logs stream until the task reaches a terminal status.
    if (!taskDetail || taskDetail.hidden || !state.selectedTaskId || state.detailTerminal) return;
    const body = await request(`/api/v4/software/tasks/${encodeURIComponent(state.selectedTaskId)}/logs?limit=200`);
    renderTaskDetail(body);
  };

  /* ------------------------------- installed ------------------------------- */

  const renderInstalled = (items) => {
    if (!installedList) return;
    installedList.innerHTML = items.map((item) => {
      const badge = !item.available
        ? '<span class="software-task-status failed">不支持</span>'
        : item.installed ? '<span class="software-task-status success">已安装</span>' : '<span class="software-task-status">未安装</span>';
      return `<div class="software-task-row">${badge}<span class="software-task-main"><strong>${escape(item.name)}</strong><small>版本 ${escape(item.version || '-')} · ${escape(item.source || '-')}</small></span></div>`;
    }).join('') || '<p class="empty-hint">未找到受控软件</p>';
  };

  const loadInstalled = async () => {
    const hostId = hostSelect?.value || '';
    const requestID = ++state.installedRequest;
    if (!hostId) { renderInstalled([]); if (installedStatus) installedStatus.textContent = '请选择主机'; return; }
    renderInstalled([]);
    if (installedStatus) installedStatus.textContent = '查询中';
    try {
      const body = await request(`/api/v4/software/installed?hostId=${encodeURIComponent(hostId)}`);
      if (requestID !== state.installedRequest || (hostSelect?.value || '') !== hostId) return;
      renderInstalled(body.installed || []);
      if (installedStatus) installedStatus.textContent = '已更新';
    } catch (error) {
      if (requestID !== state.installedRequest || (hostSelect?.value || '') !== hostId) return;
      renderInstalled([]);
      if (installedStatus) installedStatus.textContent = error.message || '查询失败';
      setMessage(`已安装软件查询失败：${error.message}`);
    }
  };

  /* --------------------------------- events -------------------------------- */

  searchInput?.addEventListener('input', () => { state.page = 1; renderCatalog(); });
  categorySelect?.addEventListener('change', () => { state.page = 1; renderCatalog(); });

  pagination?.addEventListener('click', (event) => {
    const button = event.target.closest('[data-software-page]');
    if (!button || button.disabled) return;
    state.page += button.dataset.softwarePage === 'next' ? 1 : -1;
    renderCatalog();
  });

  catalogGrid?.addEventListener('click', (event) => {
    const card = event.target.closest('.software-card');
    if (!card) return;
    if (card.dataset.productKind === 'bundle') selectBundle(card.dataset.softwareId);
    else selectSoftware(card.dataset.softwareId);
  });

  root.addEventListener('click', (event) => {
    const tab = event.target.closest('[data-software-workspace-tab]');
    if (tab) activateWorkspaceTab(tab.dataset.softwareWorkspaceTab);
  });

  hostSelect?.addEventListener('change', () => {
    hostSelect.classList.toggle('connected', Boolean(hostSelect.value));
    updateTopActions();
    void loadInstalled();
  });

  preflightButton?.addEventListener('click', () => {
    if (!hostSelect?.value) { setMessage('请先选择目标服务器'); return; }
    if (!state.selectedSoftwareId && !state.selectedBundleId) { setMessage('请先从目录选择一个软件或架构方案'); return; }
    void withBusy(preflightButton, '预检中…', async () => {
      if (state.selectedBundleId) { await runPreflight('', ''); return; }
      await runPreflight(state.selectedSoftwareId, versionSelect?.value || '');
    });
  });

  installButton?.addEventListener('click', () => {
    void withBusy(installButton, '提交中…', async () => {
      if (state.selectedBundleId) { await deployBundle(); return; }
      await deploySingleSoftware('install');
    });
  });

  uninstallButton?.addEventListener('click', () => {
    if (state.selectedBundleId) { setMessage('架构方案暂不支持一键删除，请逐个卸载组件软件'); return; }
    void withBusy(uninstallButton, '删除中…', () => deploySingleSoftware('uninstall'));
  });
  upgradeButton?.addEventListener('click', () => {
    if (state.selectedBundleId) { setMessage('架构方案请重新部署对应组件'); return; }
    void withBusy(upgradeButton, '升级中…', () => deploySingleSoftware('upgrade'));
  });

  $('[data-software-bundle-preflight]')?.addEventListener('click', (event) => {
    if (!hostSelect?.value) { setMessage('请先选择目标服务器'); return; }
    void withBusy(event.currentTarget, '预检中…', () => runPreflight('', ''));
  });
  $('[data-software-plan]')?.addEventListener('click', () => { void showBundlePlan(); });
  $('[data-software-bundle-deploy]')?.addEventListener('click', (event) => {
    void withBusy(event.currentTarget, '部署中…', () => deployBundle());
  });

  bundleVersionSelect?.addEventListener('change', () => {
    renderBundleModules();
    if (planOutput) planOutput.hidden = true;
  });
  bundleModules?.addEventListener('change', (event) => {
    if (!event.target.closest('[data-bundle-component]')) return;
    if (bundleVersionSelect) bundleVersionSelect.value = 'custom';
    if (planOutput) planOutput.hidden = true;
  });

  $('[data-software-refresh]')?.addEventListener('click', () => loadTasks().catch((error) => { setMessage(error.message); }));
  taskFilter?.addEventListener('change', () => loadTasks().catch((error) => { setMessage(error.message); }));
  $('[data-software-installed-refresh]')?.addEventListener('click', () => { void loadInstalled(); });

  taskList?.addEventListener('click', (event) => {
    const row = event.target.closest('[data-task-details]');
    if (row) void openTaskDetail(row.dataset.taskDetails);
  });

  root.addEventListener('click', async (event) => {
    const cancel = event.target.closest('[data-task-cancel]');
    if (!cancel || !cancel.dataset.taskCancel) return;
    try {
      await request(`/api/v4/software/tasks/${encodeURIComponent(cancel.dataset.taskCancel)}/cancel`, { method: 'POST' });
      setMessage('已请求取消任务');
      state.detailTerminal = false;
      await loadTasks();
      await refreshOpenDetail();
    } catch (error) { setMessage(error.message); }
  });

  $('[data-software-detail-close]')?.addEventListener('click', () => {
    if (taskDetail) taskDetail.hidden = true;
    state.selectedTaskId = '';
  });

  /* ---------------------------------- init ---------------------------------- */

  const init = async () => {
    try {
      await loadCatalog();
      await loadTasks();
      void loadInstalled();
    } catch (error) {
      if (statusBadge) statusBadge.textContent = '不可用';
      if (catalogGrid) catalogGrid.innerHTML = `<p class="empty-hint">目录加载失败：${escape(error.message)}</p>`;
      setMessage(error.message);
    }
    window.setInterval(() => {
      loadTasks().catch((error) => setMessage(`任务列表刷新失败：${error.message}`));
      refreshOpenDetail().catch((error) => setMessage(`任务日志刷新失败：${error.message}`));
    }, 3000);
  };
  init();
})();
