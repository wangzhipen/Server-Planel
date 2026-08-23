/**
 * V4 alert center runtime. Renders the production alerting workbench markup
 * (summary chips, active/history lists, rule cards and rule form) against the
 * Go AlertService API under /api/v4/alerts. Durations are exchanged with the
 * API in seconds; the form labels and placeholders state the unit explicitly.
 */
(() => {
  const root = document.querySelector('[data-v4-alerts]');
  if (!root) return;
  const $ = (selector) => root.querySelector(selector);
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const icon = (name) => (typeof globalThis.uiIcon === 'function' ? globalThis.uiIcon(name) : '');
  const status = $('[data-alert-status]');
  const message = $('[data-alert-message]');
  const form = $('[data-alert-rule-form]');
  const summary = $('[data-alert-summary]');
  const activeCount = $('[data-alert-active-count]');
  const activeList = $('[data-alert-active-list]');
  const historyList = $('[data-alert-history-list]');
  const ruleList = $('[data-alert-rules]');
  const stateFilter = $('[data-alert-history-state]');
  const severityFilter = $('[data-alert-history-severity]');
  let rules = [];
  let alerts = [];
  const detailCache = {};
  const deleteArmed = new Map();

  const STATE_LABELS = { pending: '等待中', firing: '触发中', resolved: '已恢复' };
  const SEVERITY_LABELS = { critical: '严重', warning: '警告', info: '提示' };
  const METRIC_LABELS = { cpu_percent: 'CPU 使用率', memory_percent: '内存使用率', disk_percent: '磁盘使用率', load_1: '1 分钟负载', agent_offline: 'Agent 离线', tunnel_disconnected: 'Tunnel 断开', collection_failed: '采集失败' };

  const stateLabel = (value) => STATE_LABELS[value] || '未知';
  const severityLabel = (value) => SEVERITY_LABELS[value] || value || '未知';
  const metricLabel = (value) => METRIC_LABELS[value] || value || '-';
  const hostLabel = (id) => {
    const options = form?.elements?.hostId?.options;
    const option = options ? [...options].find((item) => item.value === id) : null;
    return option ? option.textContent : (id || '-');
  };
  const formatTime = (value) => {
    if (!value) return '';
    const date = new Date(value);
    if (Number.isNaN(date.getTime()) || date.getFullYear() <= 1) return '';
    return date.toLocaleString();
  };
  const badge = (type, value) => `<span class="alerting-badge ${type}-${escape(value)}">${escape(type === 'severity' ? severityLabel(value) : stateLabel(value))}</span>`;
  const emptyHint = (text) => `<p class="alerting-empty"><span>${icon('check')}</span>${escape(text)}</p>`;
  const toast = (text, kind) => {
    const container = document.getElementById('toastContainer');
    if (!container || !text) return;
    const item = document.createElement('div');
    item.className = `toast ${kind || 'info'}`;
    item.textContent = text;
    container.appendChild(item);
    window.setTimeout(() => { item.style.opacity = '0'; window.setTimeout(() => item.remove(), 350); }, 3200);
  };
  const request = async (url, options) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || '请求失败');
    return body;
  };

  const renderSummary = () => {
    const active = alerts.filter((item) => item.State !== 'resolved');
    const critical = active.filter((item) => item.Severity === 'critical').length;
    const warning = active.filter((item) => item.Severity === 'warning').length;
    if (activeCount) activeCount.textContent = String(active.length);
    if (!summary) return;
    summary.innerHTML = `<span class="alerting-summary-item ${critical ? 'critical' : ''}">${icon('alert')}严重 <b>${critical}</b></span><span class="alerting-summary-item ${warning ? 'warning' : ''}">${icon('activity')}警告 <b>${warning}</b></span><span class="alerting-summary-item">${icon('shield')}启用规则 <b>${rules.filter((item) => item.Enabled).length}</b></span>`;
  };

  const detailButton = (id, iconName) => `<button class="btn btn-secondary btn-sm icon-label" type="button" data-alert-detail="${escape(id)}">${icon(iconName)}<span>详情</span></button>`;

  const renderActive = () => {
    if (!activeList) return;
    const active = alerts.filter((item) => item.State !== 'resolved');
    activeList.innerHTML = active.length ? active.map((item) => {
      const mount = item.MountPoint ? ` · ${escape(item.MountPoint)}` : '';
      return `<article class="alerting-item alerting-item-${escape(item.Severity)}"><div class="alerting-item-main"><div><strong>${escape(item.RuleName)}</strong><small>${escape(item.HostName)}${mount} · ${escape(metricLabel(item.Metric))}</small></div>${badge('severity', item.Severity)}</div><div class="alerting-item-meta"><span>${badge('state', item.State)}</span><span>当前 ${escape(String(item.CurrentValue ?? '-'))} ${escape(item.Operator)} 阈值 ${escape(String(item.Threshold ?? '-'))}</span><span>${escape(formatTime(item.FiredAt) || formatTime(item.FirstObservedAt))}</span></div>${detailButton(item.ID, 'log')}</article>`;
    }).join('') : emptyHint('暂无活动告警，当前规则未触发。');
  };

  const renderHistory = () => {
    if (!historyList) return;
    const state = stateFilter?.value || '';
    const severity = severityFilter?.value || '';
    const rows = alerts.filter((item) => (!state || item.State === state) && (!severity || item.Severity === severity));
    historyList.innerHTML = rows.length ? rows.map((item) => `<article class="alerting-item"><div class="alerting-item-main"><div><strong>${escape(item.RuleName)}</strong><small>${escape(item.HostName)} · ${escape(metricLabel(item.Metric))}</small></div><div class="alerting-badges">${badge('severity', item.Severity)}${badge('state', item.State)}</div></div><div class="alerting-item-meta"><span>${escape(formatTime(item.ResolvedAt) || formatTime(item.FiredAt) || formatTime(item.FirstObservedAt))}</span><span>${item.ResolvedReason ? `原因：${escape(item.ResolvedReason)}` : `值：${escape(String(item.CurrentValue ?? '-'))}`}</span></div>${detailButton(item.ID, 'eye')}</article>`).join('') : emptyHint('没有符合筛选条件的告警记录。');
  };

  const renderRules = () => {
    if (!ruleList) return;
    ruleList.innerHTML = rules.length ? rules.map((item) => `<article class="alerting-item"><div class="alerting-item-main"><div><strong>${escape(item.Name)}</strong><small>${escape(metricLabel(item.Metric))} ${escape(item.Operator)} ${escape(String(item.Threshold))} · ${escape(String(item.DurationSeconds))} 秒 · ${escape(hostLabel(item.HostID))}</small></div><span class="alerting-enabled ${item.Enabled ? 'enabled' : 'disabled'}">${item.Enabled ? '已启用' : '已停用'}</span></div><div class="alerting-item-actions"><button class="btn btn-secondary btn-sm" type="button" data-alert-edit="${escape(item.ID)}" title="编辑规则" aria-label="编辑规则">${icon('edit')}</button><button class="btn btn-secondary btn-sm" type="button" data-alert-toggle="${escape(item.ID)}" title="${item.Enabled ? '停用规则' : '启用规则'}" aria-label="${item.Enabled ? '停用规则' : '启用规则'}">${icon(item.Enabled ? 'stop' : 'check')}</button><button class="btn btn-secondary btn-sm file-action-danger" type="button" data-alert-delete="${escape(item.ID)}" title="删除规则" aria-label="删除规则">${icon('trash')}</button></div></article>`).join('') : emptyHint('暂无告警规则。可先从当前主机创建一条规则。');
  };

  const renderAll = () => { renderSummary(); renderActive(); renderHistory(); renderRules(); };

  const load = async () => {
    const hostID = form?.elements?.hostId?.value || '';
    const query = `?hostId=${encodeURIComponent(hostID)}`;
    const [rulesBody, alertsBody] = await Promise.all([request(`/api/v4/alerts/rules${query}`), request(`/api/v4/alerts${query}`)]);
    rules = rulesBody.rules || [];
    alerts = alertsBody.alerts || [];
    for (const key of Object.keys(detailCache)) delete detailCache[key];
    renderAll();
    if (status) status.textContent = `更新于 ${new Date().toLocaleTimeString()} · 当前主机规则与告警状态已加载`;
  };

  const setMessage = (text) => { if (message) message.textContent = text; };

  const resetForm = () => {
    if (!form) { setMessage(''); return; }
    form.reset();
    if (form.elements.id) form.elements.id.value = '';
    if (form.elements.threshold) form.elements.threshold.value = '90';
    if (form.elements.durationSeconds) form.elements.durationSeconds.value = '300';
    if (form.elements.recoveryDurationSeconds) form.elements.recoveryDurationSeconds.value = '0';
    if (form.elements.cooldownSeconds) form.elements.cooldownSeconds.value = '0';
    if (form.elements.enabled) form.elements.enabled.checked = true;
    setMessage('');
  };

  const editRule = (id) => {
    if (!form) return;
    const rule = rules.find((item) => item.ID === id);
    if (!rule) return;
    for (const [key, value] of Object.entries({ id: rule.ID, name: rule.Name, hostId: rule.HostID, metric: rule.Metric, operator: rule.Operator, threshold: rule.Threshold, severity: rule.Severity, durationSeconds: rule.DurationSeconds, recoveryDurationSeconds: rule.RecoveryDurationSeconds, cooldownSeconds: rule.CooldownSeconds })) { if (form.elements[key]) form.elements[key].value = value; }
    if (form.elements.enabled) form.elements.enabled.checked = rule.Enabled;
    form.elements.name?.focus();
  };

  const payloadFromRule = (rule, enabled) => ({ name: rule.Name, hostId: rule.HostID, metric: rule.Metric, operator: rule.Operator, threshold: rule.Threshold, severity: rule.Severity, durationSeconds: rule.DurationSeconds, recoveryDurationSeconds: rule.RecoveryDurationSeconds, cooldownSeconds: rule.CooldownSeconds, enabled });

  const toggleDetail = async (button) => {
    const article = button.closest('.alerting-item');
    if (!article) return;
    const existing = article.querySelector('[data-alert-detail-panel]');
    if (existing) { existing.remove(); return; }
    const panel = document.createElement('div');
    panel.setAttribute('data-alert-detail-panel', '');
    panel.innerHTML = '<div class="alerting-item-meta"><span>正在加载告警详情…</span></div>';
    article.appendChild(panel);
    try {
      const id = button.dataset.alertDetail;
      const body = detailCache[id] || await request(`/api/v4/alerts/${encodeURIComponent(id)}`);
      detailCache[id] = body;
      const info = body.alert || {};
      const events = body.events || [];
      const head = `<div class="alerting-item-meta"><span>峰值 ${escape(String(info.PeakValue ?? '-'))}</span><span>阈值 ${escape(info.Operator || '')} ${escape(String(info.Threshold ?? '-'))}</span><span>${info.ResolvedReason ? `原因：${escape(info.ResolvedReason)}` : `状态：${escape(stateLabel(info.State))}`}</span></div>`;
      const rows = events.map((item) => `<div class="alerting-item-meta"><span>${escape(formatTime(item.OccurredAt))}</span><span>${escape(stateLabel(item.Type))}</span><span>${escape(item.Message)}</span></div>`).join('');
      panel.innerHTML = head + (rows || emptyHint('暂无事件'));
    } catch (error) {
      panel.innerHTML = `<div class="alerting-item-meta"><span>${escape(error.message)}</span></div>`;
    }
  };

  const toggleRule = async (button) => {
    const rule = rules.find((item) => item.ID === button.dataset.alertToggle);
    if (!rule) return;
    try {
      await request(`/api/v4/alerts/rules/${encodeURIComponent(rule.ID)}`, { method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payloadFromRule(rule, !rule.Enabled)) });
      toast(rule.Enabled ? '告警规则已停用' : '告警规则已启用', 'success');
      await load();
    } catch (error) { toast(error.message, 'error'); }
  };

  const deleteRule = async (button) => {
    const id = button.dataset.alertDelete;
    if (!id) return;
    if (!deleteArmed.has(id)) {
      deleteArmed.set(id, window.setTimeout(() => {
        deleteArmed.delete(id);
        button.innerHTML = icon('trash');
        button.title = '删除规则';
      }, 3000));
      button.innerHTML = icon('close');
      button.title = '再次点击确认删除';
      return;
    }
    window.clearTimeout(deleteArmed.get(id));
    deleteArmed.delete(id);
    try {
      await request(`/api/v4/alerts/rules/${encodeURIComponent(id)}`, { method: 'DELETE' });
      toast('告警规则已删除', 'success');
      await load();
    } catch (error) { toast(error.message, 'error'); }
  };

  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const data = Object.fromEntries(new FormData(form));
    const payload = { name: (data.name || '').trim(), hostId: data.hostId, metric: data.metric, operator: data.operator, threshold: Number(data.threshold), severity: data.severity, durationSeconds: Number(data.durationSeconds), recoveryDurationSeconds: Number(data.recoveryDurationSeconds), cooldownSeconds: Number(data.cooldownSeconds), enabled: data.enabled === 'on' };
    if (!payload.name || !payload.hostId || !Number.isFinite(payload.threshold) || payload.threshold < 0) {
      message.textContent = '请完整填写规则名称、主机与有效阈值';
      return;
    }
    const id = data.id;
    try {
      await request(id ? `/api/v4/alerts/rules/${encodeURIComponent(id)}` : '/api/v4/alerts/rules', { method: id ? 'PATCH' : 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });
      message.textContent = id ? '规则已更新' : '规则已保存';
      toast(id ? '告警规则已更新' : '告警规则已创建', 'success');
      resetForm();
      await load();
    } catch (error) {
      message.textContent = error.message;
      toast(error.message, 'error');
    }
  });

  $('[data-alert-reset]')?.addEventListener('click', () => { resetForm(); form.elements.name.focus(); });
  $('[data-alert-refresh]')?.addEventListener('click', () => load().catch((error) => { status.textContent = '告警数据加载失败'; toast(error.message, 'error'); }));
  stateFilter.addEventListener('change', renderHistory);
  severityFilter.addEventListener('change', renderHistory);
  form.elements.hostId.addEventListener('change', () => load().catch((error) => { status.textContent = '告警数据加载失败'; toast(error.message, 'error'); }));

  root.addEventListener('click', (event) => {
    const button = event.target.closest('button');
    if (!button || !root.contains(button)) return;
    if (button.dataset.alertDetail) { toggleDetail(button); return; }
    if (button.dataset.alertEdit) { editRule(button.dataset.alertEdit); return; }
    if (button.dataset.alertToggle) { toggleRule(button); return; }
    if (button.dataset.alertDelete) { deleteRule(button); return; }
  });

  load().catch((error) => { status.textContent = '告警数据加载失败'; message.textContent = error.message; });
  window.setInterval(() => load().catch(() => {}), 15000);
})();
