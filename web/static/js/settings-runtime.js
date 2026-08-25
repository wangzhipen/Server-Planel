/**
 * Settings page runtime. Mirrors the formal UI behavior from js/app.js and
 * js/admin-console.js while staying on the V4 Go API surface:
 * - GET/PUT /api/v4/settings/panel (13 panel settings, admin only)
 * - GET /api/v4/ai/providers (read-only provider list)
 * - GET /api/v4/hosts, GET /api/v4/audit (admin console metrics)
 * - GET /health, GET /ready (panel status and readiness checks)
 * No secrets are persisted; AI fields are display-only because V4 has no
 * provider-management or password-change endpoints.
 */
(() => {
  const card = document.querySelector('[data-v4-settings]');
  if (!card) return;
  const adminCard = document.querySelector('[data-v4-admin]');
  const form = card.querySelector('[data-settings-form]');
  const saveState = card.querySelector('[data-settings-status]');
  const message = card.querySelector('[data-settings-message]');

  const escapeHtml = value => String(value ?? '').replace(/[&<>"']/g, ch => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
  const hydrateIcons = () => globalThis.hydrateUiIcons?.(document);

  const request = async (url, options) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || `请求失败（${response.status}）`);
    return body;
  };
  // /ready answers 503 with a JSON body when dependencies are missing, so the
  // admin console probes it without treating the status code as a failure.
  const probe = async url => {
    try {
      const response = await serverPanelApi.fetch(url, { credentials: 'same-origin' });
      return await response.json().catch(() => ({}));
    } catch { return {}; }
  };

  // === Settings tabs (client-side switching, same contract as js/app.js) ===
  // 用户管理 pane is rendered next to the workspace card by the production
  // template, so keep it in the same tab state machine and scope pane updates
  // to the document rather than only the card.
  const TABS = ['general', 'credentials', 'ai', 'security', 'users'];
  const activateSettingsTab = (tab = 'general') => {
    const selected = TABS.includes(tab) ? tab : 'general';
    card.querySelectorAll('[data-settings-tab]').forEach(button => {
      const active = button.dataset.settingsTab === selected;
      button.classList.toggle('active', active);
      button.setAttribute('aria-selected', String(active));
    });
    document.querySelectorAll('[data-settings-pane]').forEach(pane => pane.classList.toggle('active', pane.dataset.settingsPane === selected));
  };
  card.querySelectorAll('[data-settings-tab]').forEach(button => button.addEventListener('click', () => activateSettingsTab(button.dataset.settingsTab)));

  // === Save-state badge (ui-save-state tones from v3.css) ===
  const setSaveState = (label, tone = '') => {
    if (!saveState) return;
    saveState.textContent = label;
    saveState.className = `ui-save-state ${tone}`.trim();
  };

  // === General pane: 13 panel settings persisted on the Go server ===
  const LIMITS = {
    terminalFontSize: [12, 20, 14],
    toastDuration: [1000, 60000, 3500],
    monitorInterval: [5000, 120000, 10000],
    monitorSampleIntervalSeconds: [30, 3600, 60],
    monitorRetentionDays: [1, 90, 7],
    monitorMaxConcurrency: [1, 20, 5],
    alertHistoryRetentionDays: [1, 365, 90],
    notificationHistoryRetentionDays: [1, 365, 30],
    softwareTaskMaxConcurrency: [1, 10, 2],
    softwareTaskTimeoutSeconds: [60, 7200, 1800],
    softwareTaskRetentionDays: [1, 365, 90],
    softwareTaskLogRetentionDays: [1, 365, 30],
  };
  const clamp = (key, raw) => {
    const [min, max, fallback] = LIMITS[key];
    const value = Number(raw);
    return Math.max(min, Math.min(max, Number.isFinite(value) && value > 0 ? value : fallback));
  };
  const fillForm = (settings = {}) => {
    if (form.elements.defaultDir) form.elements.defaultDir.value = settings.defaultDir || '';
    for (const key of Object.keys(LIMITS)) {
      const input = form.elements[key];
      if (input) input.value = clamp(key, settings[key]);
    }
  };
  const collectForm = () => {
    const data = { defaultDir: String(form.elements.defaultDir?.value || '').trim() };
    for (const key of Object.keys(LIMITS)) data[key] = clamp(key, form.elements[key]?.value);
    return data;
  };

  const loadSettings = async () => {
    try {
      const body = await request('/api/v4/settings/panel');
      fillForm(body.settings || {});
      setSaveState('未修改');
      if (message) message.textContent = '';
    } catch (error) {
      setSaveState('加载失败', 'error');
      if (message) message.textContent = error.message;
    }
  };

  form?.addEventListener('input', event => {
    if (event.target.matches('input, select, textarea')) setSaveState('有修改', 'dirty');
  });
  form?.addEventListener('submit', async event => {
    event.preventDefault();
    setSaveState('保存中', 'saving');
    if (message) message.textContent = '';
    const data = collectForm();
    try {
      const body = await request('/api/v4/settings/panel', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(data) });
      fillForm(body.settings || data);
      setSaveState('保存成功', 'success');
    } catch (error) {
      setSaveState('保存失败', 'error');
      if (message) message.textContent = error.message;
    }
  });

  // === AI pane: display-only view of the server-configured provider ===
  const aiPane = card.querySelector('[data-settings-pane="ai"]');
  const setupAiPane = () => {
    if (!aiPane) return;
    const ids = ['settingAiProvider', 'settingAiModelPreset', 'settingAiBaseUrl', 'settingAiModel', 'settingAiReasoning', 'settingAiApiKey', 'settingAiCustomProviderName', 'settingAiCustomBaseUrl', 'settingAiCustomModel', 'settingAiCustomVision', 'btnTestAiConnection', 'btnAddAiCustomProvider', 'btnTestAiCustomProvider'];
    ids.forEach(id => { const el = aiPane.querySelector(`#${id}`); if (el) el.disabled = true; });
    const renderList = providers => {
      const list = aiPane.querySelector('#aiCustomProviderList');
      if (!list) return;
      const capabilityText = capability => capability ? `Chat: ${capability.chat ? 'YES' : 'NO'} · Stream: ${capability.stream ? 'YES' : 'NO'} · Tools: ${capability.tools ? 'YES' : 'NO'} · Fallback: ${capability.fallback ? 'YES' : 'NO'}` : '尚未测试能力';
      list.innerHTML = providers.length
        ? providers.map(provider => `<article class="ai-custom-provider"><div class="ai-custom-provider-main"><strong>${escapeHtml(provider.name || provider.id)}</strong><span>${escapeHtml(provider.model || '未指定模型')}</span><small>服务端配置 · ${provider.reasoning ? '支持深度思考' : '标准模式'}</small><small class="ai-capability-report">${escapeHtml(capabilityText(provider.capabilities))}</small></div></article>`).join('')
        : '<p class="ai-custom-empty">服务端未配置 AI Provider。</p>';
    };
    const hint = aiPane.querySelector('#aiApiKeyStatus');
    request('/api/v4/ai/providers').then(body => {
      const providers = body.providers || [];
      const providerSelect = aiPane.querySelector('#settingAiProvider');
      const presetSelect = aiPane.querySelector('#settingAiModelPreset');
      if (providerSelect) providerSelect.innerHTML = providers.length ? providers.map(provider => `<option value="${escapeHtml(provider.id)}">${escapeHtml(provider.name || provider.id)}</option>`).join('') : '<option value="">未配置</option>';
      const provider = providers[0];
      if (provider) {
        const modelInput = aiPane.querySelector('#settingAiModel');
        const reasoningInput = aiPane.querySelector('#settingAiReasoning');
        if (presetSelect) presetSelect.innerHTML = `<option value="${escapeHtml(provider.model || '')}">${escapeHtml(provider.model || '未指定模型')}</option>`;
        if (modelInput) modelInput.value = provider.model || '';
        if (reasoningInput) reasoningInput.checked = Boolean(provider.reasoning);
      } else if (presetSelect) {
        presetSelect.innerHTML = '<option value="">未配置</option>';
      }
      renderList(providers);
      if (hint) hint.textContent = providers.length ? 'AI 服务由服务端配置；能力探测结果决定 Native Tools 或安全 Fallback Tool Loop。API Key 不会返回到浏览器。' : '服务端未配置 AI Provider，AI 助手暂不可用。';
    }).catch(() => {
      renderList([]);
      if (hint) hint.textContent = 'AI 服务暂不可用，无法读取服务端 Provider 配置。';
    });
  };

  // === Security pane: V4 has no password-change endpoint (panelctl manages it) ===
  const PASSWORD_NOTE = '登录密码由服务端 panelctl admin create 本地初始化，V4 暂未提供在线修改密码接口。';
  const showNote = (note, text) => {
    if (!note) return;
    note.textContent = text;
    note.hidden = false;
  };
  card.querySelector('#btnChangePanelPassword')?.addEventListener('click', () => showNote(card.querySelector('[data-security-note]'), PASSWORD_NOTE));

  // === Admin console card: read-only overview from existing endpoints ===
  const adminMetric = (label, value, note, tone = '') => `<article class="admin-metric ${tone}"><span>${escapeHtml(label)}</span><strong>${escapeHtml(value)}</strong><small>${escapeHtml(note)}</small></article>`;
  const READINESS_LABELS = { database: '数据库', auth_session: '认证会话', agent: 'Agent 通道', monitoring: '监控服务', transfer: '传输服务', remote_desktop: '远程桌面' };
  const renderReadiness = body => {
    const container = adminCard?.querySelector('#adminReadiness');
    if (!container) return;
    const checks = body && body.checks ? body.checks : null;
    if (!checks) { container.hidden = true; container.innerHTML = ''; return; }
    const ready = body.status === 'ready';
    const items = Object.entries(READINESS_LABELS).map(([key, label]) => {
      const pass = Boolean(checks[key]);
      return `<article class="readiness-check ${pass ? 'pass' : 'fail'}"><span data-ui-icon="${pass ? 'check' : 'close'}" aria-hidden="true"></span><div><strong>${escapeHtml(label)}</strong><small>${pass ? '已就绪' : '未配置或不可用'}</small></div></article>`;
    }).join('');
    container.hidden = false;
    container.innerHTML = `<div class="admin-readiness-heading"><h3><span data-ui-icon="shield" aria-hidden="true"></span>生产就绪检查</h3><span class="readiness-badge ${ready ? 'ready' : 'blocked'}">${ready ? '可部署' : '存在阻塞'}</span></div><div class="admin-readiness-grid">${items}</div>`;
    hydrateIcons();
  };

  let adminLoading = false;
  const loadAdminConsole = async () => {
    if (!adminCard || adminLoading) return;
    adminLoading = true;
    const refresh = adminCard.querySelector('#btnRefreshAdmin');
    if (refresh) refresh.disabled = true;
    try {
      const [health, ready, hostsBody, auditBody, providersBody] = await Promise.all([
        probe('/health'),
        probe('/ready'),
        request('/api/v4/hosts').catch(() => null),
        request('/api/v4/audit?limit=100').catch(() => null),
        request('/api/v4/ai/providers').catch(() => null),
      ]);
      const overview = adminCard.querySelector('#adminOverview');
      if (!overview) return;
      const username = adminCard.dataset.username || '-';
      const role = adminCard.dataset.role || '';
      const hostCount = hostsBody?.hosts?.length;
      const events = auditBody?.events || [];
      const failed = events.filter(event => event.Outcome === 'failed' || event.outcome === 'failed').length;
      const provider = providersBody?.providers?.[0] || null;
      const healthOk = health && health.status === 'ok';
      const databaseOk = Boolean(health?.checks?.database);
      overview.innerHTML = [
        adminMetric('当前账户', username, role ? `角色：${role}` : '系统仅允许管理员登录'),
        adminMetric('登录会话', '当前会话', '会话凭据由服务端 HttpOnly Cookie 管理'),
        adminMetric('已授权主机', hostCount == null ? '—' : String(hostCount), hostCount == null ? '主机列表暂不可用' : '当前账户可访问的主机数'),
        adminMetric('面板状态', healthOk ? '正常' : '异常', `版本 ${health?.version || '-'} · 数据库${databaseOk ? '连接正常' : '未连接'}`, healthOk ? '' : 'warning'),
        adminMetric('审计记录', auditBody ? `${events.length}${auditBody.hasMore ? '+' : ''}` : '—', auditBody ? `成功 ${events.length - failed} · 失败 ${failed}` : '审计服务暂不可用', failed ? 'warning' : ''),
        adminMetric('AI Provider', provider ? provider.name || provider.id : '未配置', provider ? provider.model || '未指定模型' : 'AI 助手暂不可用'),
      ].join('');
      renderReadiness(ready);
      hydrateIcons();
    } finally {
      adminLoading = false;
      if (refresh) refresh.disabled = false;
    }
  };

  adminCard?.querySelector('#btnRefreshAdmin')?.addEventListener('click', loadAdminConsole);
  adminCard?.querySelector('#btnAdminPassword')?.addEventListener('click', () => showNote(adminCard.querySelector('[data-admin-note]'), PASSWORD_NOTE));
  adminCard?.querySelector('#btnAdminSettings')?.addEventListener('click', () => {
    activateSettingsTab('general');
    card.scrollIntoView({ behavior: 'smooth', block: 'start' });
  });
  card.querySelectorAll('[data-settings-goto-admin]').forEach(button => button.addEventListener('click', () => adminCard?.scrollIntoView({ behavior: 'smooth', block: 'start' })));

  // === Init ===
  activateSettingsTab();
  setupAiPane();
  loadSettings();
  loadAdminConsole();
})();
