/**
 * Alerting workbench for rules, active lifecycle state, history, and Webhook channels.
 * All server calls use the authenticated HTTP boundary and no secret is read back to UI.
 */
const AlertingState = {
  initialized: false,
  loading: false,
  rules: [],
  channels: [],
  alerts: [],
};

function alertingNumber(value, fallback = 0) {
  const number = Number(value);
  return Number.isFinite(number) ? number : fallback;
}

function alertingMinutesToSeconds(value) {
  return Math.max(0, Math.min(86400, Math.round(alertingNumber(value) * 60)));
}

function alertingSecondsToMinutes(value) {
  return Math.round(alertingNumber(value) / 60);
}

function alertingStateLabel(value) {
  return ({ pending: '等待中', firing: '触发中', resolved: '已恢复' })[value] || '未知';
}

function alertingSeverityLabel(value) {
  return value === 'critical' ? '严重' : '警告';
}

function alertingMetricLabel(value) {
  return ({ cpu_percent: 'CPU 使用率', memory_percent: '内存使用率', disk_percent: '磁盘使用率', load_1: '1 分钟负载', collection_failed: '采集失败' })[value] || value;
}

function alertingOperatorLabel(value) {
  return ({ '>': '>', '>=': '>=', '<': '<', '<=': '<=', '==': '=' })[value] || value;
}

function alertingHostOptions(selected = '') {
  const hosts = HostStore.list();
  return hosts.length
    ? hosts.map(host => `<option value="${escapeHtml(host.id)}" ${host.id === selected ? 'selected' : ''}>${escapeHtml(`${host.name} · ${host.host}`)}</option>`).join('')
    : '<option value="">暂无可用主机</option>';
}

function renderAlertingHostOptions(selected = '') {
  const select = $('#alertRuleHost');
  if (!select) return;
  const current = selected || select.value;
  select.innerHTML = alertingHostOptions(current);
}

function renderAlertingChannelOptions(selected = '') {
  const select = $('#alertRuleChannel');
  if (!select) return;
  const current = selected || select.value;
  select.innerHTML = `<option value="">不发送通知</option>${AlertingState.channels.map(channel => `<option value="${escapeHtml(channel.id)}" ${channel.id === current ? 'selected' : ''}>${escapeHtml(channel.name)}${channel.enabled ? '' : '（已停用）'}</option>`).join('')}`;
}

function alertingBadge(type, value) {
  const label = type === 'severity' ? alertingSeverityLabel(value) : alertingStateLabel(value);
  return `<span class="alerting-badge ${type}-${escapeHtml(value)}">${escapeHtml(label)}</span>`;
}

function alertingEmpty(message) {
  return `<p class="alerting-empty"><span>${uiIcon('check')}</span>${escapeHtml(message)}</p>`;
}

function renderAlertSummary() {
  const active = AlertingState.alerts.filter(item => item.state !== 'resolved');
  const critical = active.filter(item => item.severity === 'critical').length;
  const warning = active.filter(item => item.severity === 'warning').length;
  $('#activeAlertCount').textContent = String(active.length);
  $('#alertingSummary').innerHTML = `<span class="alerting-summary-item ${critical ? 'critical' : ''}">${uiIcon('alert')}严重 <b>${critical}</b></span><span class="alerting-summary-item ${warning ? 'warning' : ''}">${uiIcon('activity')}警告 <b>${warning}</b></span><span class="alerting-summary-item">${uiIcon('shield')}启用规则 <b>${AlertingState.rules.filter(rule => rule.enabled).length}</b></span>`;
}

function renderActiveAlerts() {
  const active = AlertingState.alerts.filter(item => item.state !== 'resolved');
  $('#activeAlertList').innerHTML = active.length ? active.map(alert => `<article class="alerting-item alerting-item-${escapeHtml(alert.severity)}"><div class="alerting-item-main"><div><strong>${escapeHtml(alert.ruleName)}</strong><small>${escapeHtml(alert.hostName)}${alert.mountPoint ? ` · ${escapeHtml(alert.mountPoint)}` : ''} · ${escapeHtml(alertingMetricLabel(alert.metric))}</small></div>${alertingBadge('severity', alert.severity)}</div><div class="alerting-item-meta"><span>${alertingBadge('state', alert.state)}</span><span>当前 ${escapeHtml(String(alert.currentValue ?? '-'))} ${escapeHtml(alertingOperatorLabel(alert.operator))} 阈值 ${escapeHtml(String(alert.threshold))}</span><span>${escapeHtml(formatTime(alert.firedAt || alert.firstObservedAt))}</span></div><button class="btn btn-secondary btn-sm icon-label" type="button" data-alert-detail="${escapeHtml(alert.id)}">${uiIcon('log')}<span>详情</span></button></article>`).join('') : alertingEmpty('暂无活动告警，当前规则未触发。');
}

function renderAlertHistory() {
  const state = $('#alertHistoryState').value;
  const severity = $('#alertHistorySeverity').value;
  const rows = AlertingState.alerts.filter(item => (!state || item.state === state) && (!severity || item.severity === severity));
  $('#alertHistoryList').innerHTML = rows.length ? rows.map(alert => `<article class="alerting-item"><div class="alerting-item-main"><div><strong>${escapeHtml(alert.ruleName)}</strong><small>${escapeHtml(alert.hostName)} · ${escapeHtml(alertingMetricLabel(alert.metric))}</small></div><div class="alerting-badges">${alertingBadge('severity', alert.severity)}${alertingBadge('state', alert.state)}</div></div><div class="alerting-item-meta"><span>${escapeHtml(formatTime(alert.resolvedAt || alert.firedAt || alert.firstObservedAt))}</span><span>${alert.resolvedReason ? `原因：${escapeHtml(alert.resolvedReason)}` : `值：${escapeHtml(String(alert.currentValue ?? '-'))}`}</span></div><button class="btn btn-secondary btn-sm icon-label" type="button" data-alert-detail="${escapeHtml(alert.id)}">${uiIcon('eye')}<span>详情</span></button></article>`).join('') : alertingEmpty('没有符合筛选条件的告警记录。');
}

function renderRules() {
  $('#alertRuleList').innerHTML = AlertingState.rules.length ? AlertingState.rules.map(rule => `<article class="alerting-item"><div class="alerting-item-main"><div><strong>${escapeHtml(rule.name)}</strong><small>${escapeHtml(alertingMetricLabel(rule.metric))} ${escapeHtml(alertingOperatorLabel(rule.operator))} ${escapeHtml(String(rule.threshold))} · ${escapeHtml(`${alertingSecondsToMinutes(rule.durationSeconds)} 分钟`)} · ${escapeHtml(rule.hostId)}</small></div><span class="alerting-enabled ${rule.enabled ? 'enabled' : 'disabled'}">${rule.enabled ? '已启用' : '已停用'}</span></div><div class="alerting-item-actions"><button class="btn btn-secondary btn-sm" type="button" data-alert-rule-edit="${escapeHtml(rule.id)}" title="编辑规则" aria-label="编辑规则">${uiIcon('edit')}</button><button class="btn btn-secondary btn-sm" type="button" data-alert-rule-toggle="${escapeHtml(rule.id)}" title="${rule.enabled ? '停用规则' : '启用规则'}" aria-label="${rule.enabled ? '停用规则' : '启用规则'}">${uiIcon(rule.enabled ? 'stop' : 'check')}</button><button class="btn btn-secondary btn-sm file-action-danger" type="button" data-alert-rule-delete="${escapeHtml(rule.id)}" title="删除规则" aria-label="删除规则">${uiIcon('trash')}</button></div></article>`).join('') : alertingEmpty('暂无告警规则。可先从当前主机创建一条规则。');
}

function renderChannels() {
  $('#alertChannelList').innerHTML = AlertingState.channels.length ? AlertingState.channels.map(channel => `<article class="alerting-item"><div class="alerting-item-main"><div><strong>${escapeHtml(channel.name)}</strong><small>${escapeHtml(channel.url)}${channel.hasSecret ? ' · 已配置签名' : ' · 未配置签名'}</small></div><span class="alerting-enabled ${channel.enabled ? 'enabled' : 'disabled'}">${channel.enabled ? '已启用' : '已停用'}</span></div><div class="alerting-item-actions"><button class="btn btn-secondary btn-sm" type="button" data-alert-channel-test="${escapeHtml(channel.id)}" title="测试 Webhook" aria-label="测试 Webhook">${uiIcon('bolt')}</button><button class="btn btn-secondary btn-sm" type="button" data-alert-channel-edit="${escapeHtml(channel.id)}" title="编辑渠道" aria-label="编辑渠道">${uiIcon('edit')}</button><button class="btn btn-secondary btn-sm" type="button" data-alert-channel-toggle="${escapeHtml(channel.id)}" title="${channel.enabled ? '停用渠道' : '启用渠道'}" aria-label="${channel.enabled ? '停用渠道' : '启用渠道'}">${uiIcon(channel.enabled ? 'stop' : 'check')}</button><button class="btn btn-secondary btn-sm file-action-danger" type="button" data-alert-channel-delete="${escapeHtml(channel.id)}" title="删除渠道" aria-label="删除渠道">${uiIcon('trash')}</button></div></article>`).join('') : alertingEmpty('暂无 Webhook 渠道。告警状态仍会保存，但不会向外发送通知。');
  renderAlertingChannelOptions();
}

function renderAlerting() {
  renderAlertSummary();
  renderActiveAlerts();
  renderAlertHistory();
  renderRules();
  renderChannels();
  hydrateUiIcons($('#alertingWorkspace'));
}

async function loadAlerting() {
  if (AlertingState.loading || !AppState.isAuthenticated) return;
  AlertingState.loading = true;
  $('#alertingStatus').textContent = '正在加载告警与通知配置…';
  try {
    const query = new URLSearchParams({ pageSize: '100' });
    const selectedHost = $('#monitorHostSelect')?.value;
    if (selectedHost) query.set('hostId', selectedHost);
    const [ruleData, channelData, alertData] = await Promise.all([
      http.get(`/api/alerts/rules${selectedHost ? `?hostId=${encodeURIComponent(selectedHost)}` : ''}`),
      http.get('/api/notifications/channels'),
      http.get(`/api/alerts?${query.toString()}`),
    ]);
    AlertingState.rules = Array.isArray(ruleData.rules) ? ruleData.rules : [];
    AlertingState.channels = Array.isArray(channelData.channels) ? channelData.channels : [];
    AlertingState.alerts = Array.isArray(alertData.alerts) ? alertData.alerts : [];
    renderAlertingHostOptions(selectedHost);
    renderAlerting();
    $('#alertingStatus').textContent = `更新于 ${new Date().toLocaleTimeString()} · 当前主机规则与告警状态已加载`;
  } catch (error) {
    $('#alertingStatus').textContent = '告警数据加载失败';
    showToast(error.message, 'error');
    renderAlerting();
  } finally {
    AlertingState.loading = false;
  }
}

function resetAlertRuleForm() {
  $('#alertRuleForm').reset();
  $('#alertRuleId').value = '';
  $('#alertRuleThreshold').value = '90';
  $('#alertRuleDuration').value = '5';
  $('#alertRuleRecovery').value = '0';
  $('#alertRuleCooldown').value = '0';
  $('#alertRuleEnabled').checked = true;
  renderAlertingHostOptions($('#monitorHostSelect')?.value || '');
  renderAlertingChannelOptions();
}

function editAlertRule(id) {
  const rule = AlertingState.rules.find(item => item.id === id);
  if (!rule) return;
  $('#alertRuleId').value = rule.id;
  $('#alertRuleName').value = rule.name;
  renderAlertingHostOptions(rule.hostId);
  $('#alertRuleMetric').value = rule.metric;
  $('#alertRuleOperator').value = rule.operator;
  $('#alertRuleThreshold').value = rule.threshold;
  $('#alertRuleSeverity').value = rule.severity;
  $('#alertRuleDuration').value = alertingSecondsToMinutes(rule.durationSeconds);
  $('#alertRuleRecovery').value = alertingSecondsToMinutes(rule.recoveryDurationSeconds);
  $('#alertRuleCooldown').value = alertingSecondsToMinutes(rule.cooldownSeconds);
  renderAlertingChannelOptions(rule.channelId);
  $('#alertRuleEnabled').checked = rule.enabled;
  $('#alertRuleName').focus();
}

async function saveAlertRule(event) {
  event.preventDefault();
  const id = $('#alertRuleId').value;
  const metric = $('#alertRuleMetric').value;
  const payload = { name: $('#alertRuleName').value.trim(), hostId: $('#alertRuleHost').value, metric, operator: $('#alertRuleOperator').value, threshold: metric === 'collection_failed' ? 1 : alertingNumber($('#alertRuleThreshold').value, -1), severity: $('#alertRuleSeverity').value, durationSeconds: alertingMinutesToSeconds($('#alertRuleDuration').value), recoveryDurationSeconds: alertingMinutesToSeconds($('#alertRuleRecovery').value), cooldownSeconds: alertingMinutesToSeconds($('#alertRuleCooldown').value), channelId: $('#alertRuleChannel').value || null, enabled: $('#alertRuleEnabled').checked };
  if (!payload.name || !payload.hostId || payload.threshold < 0) { showToast('请完整填写规则名称、主机与有效阈值', 'error'); return; }
  const submit = event.submitter || $('#alertRuleForm button[type="submit"]');
  submit.disabled = true;
  try {
    await (id ? http.patch(`/api/alerts/rules/${encodeURIComponent(id)}`, payload) : http.post('/api/alerts/rules', payload));
    showToast(id ? '告警规则已更新' : '告警规则已创建', 'success');
    resetAlertRuleForm();
    await loadAlerting();
  } catch (error) { showToast(error.message, 'error'); }
  finally { submit.disabled = false; }
}

function resetAlertChannelForm() {
  $('#alertChannelForm').reset();
  $('#alertChannelId').value = '';
  $('#alertChannelEnabled').checked = true;
}

function editAlertChannel(id) {
  const channel = AlertingState.channels.find(item => item.id === id);
  if (!channel) return;
  $('#alertChannelId').value = channel.id;
  $('#alertChannelName').value = channel.name;
  $('#alertChannelUrl').value = channel.url;
  $('#alertChannelSecret').value = '';
  $('#alertChannelEnabled').checked = channel.enabled;
  $('#alertChannelName').focus();
}

async function saveAlertChannel(event) {
  event.preventDefault();
  const id = $('#alertChannelId').value;
  const secret = $('#alertChannelSecret').value;
  const payload = { name: $('#alertChannelName').value.trim(), url: $('#alertChannelUrl').value.trim(), enabled: $('#alertChannelEnabled').checked };
  if (secret) payload.secret = secret;
  const submit = event.submitter || $('#alertChannelForm button[type="submit"]');
  submit.disabled = true;
  try {
    await (id ? http.patch(`/api/notifications/channels/${encodeURIComponent(id)}`, payload) : http.post('/api/notifications/channels', payload));
    showToast(id ? 'Webhook 渠道已更新' : 'Webhook 渠道已创建', 'success');
    resetAlertChannelForm();
    await loadAlerting();
  } catch (error) { showToast(error.message, 'error'); }
  finally { submit.disabled = false; }
}

async function testAlertChannel(id = $('#alertChannelId').value) {
  if (!id) { showToast('请先保存 Webhook 渠道，再执行测试', 'info'); return; }
  const button = $('#btnTestAlertChannel');
  button.disabled = true;
  try {
    const data = await http.post(`/api/notifications/channels/${encodeURIComponent(id)}/test`, {});
    showToast(`Webhook 测试成功，HTTP ${data.responseStatus}`, 'success');
  } catch (error) { showToast(`Webhook 测试失败：${error.message}`, 'error'); }
  finally { button.disabled = false; }
}

async function showAlertDetail(id) {
  try {
    const data = await http.get(`/api/alerts/${encodeURIComponent(id)}`);
    const alert = data.alert;
    const events = (data.deliveries || []).map(item => `${item.eventType} · ${item.channelName} · ${item.status}`).join('；') || '暂无通知投递记录';
    showModal({ title: '告警详情', message: `${alert.ruleName}\n${alert.hostName} · ${alertingMetricLabel(alert.metric)}\n当前值 ${alert.currentValue ?? '-'}，阈值 ${alert.operator} ${alert.threshold}\n通知：${events}`, type: 'confirm', onConfirm: () => {} });
  } catch (error) { showToast(error.message, 'error'); }
}

function bindAlertingListActions() {
  $('#alertingWorkspace').addEventListener('click', event => {
    const target = event.target.closest('button');
    if (!target) return;
    const id = target.dataset.alertRuleEdit || target.dataset.alertChannelEdit || target.dataset.alertDetail;
    if (target.dataset.alertRuleEdit) editAlertRule(id);
    if (target.dataset.alertChannelEdit) editAlertChannel(id);
    if (target.dataset.alertDetail) showAlertDetail(id);
    if (target.dataset.alertRuleToggle) {
      const rule = AlertingState.rules.find(item => item.id === target.dataset.alertRuleToggle);
      if (rule) http.patch(`/api/alerts/rules/${encodeURIComponent(rule.id)}`, { enabled: !rule.enabled }).then(loadAlerting).catch(error => showToast(error.message, 'error'));
    }
    if (target.dataset.alertChannelToggle) {
      const channel = AlertingState.channels.find(item => item.id === target.dataset.alertChannelToggle);
      if (channel) http.patch(`/api/notifications/channels/${encodeURIComponent(channel.id)}`, { enabled: !channel.enabled }).then(loadAlerting).catch(error => showToast(error.message, 'error'));
    }
    if (target.dataset.alertChannelTest) testAlertChannel(target.dataset.alertChannelTest);
    if (target.dataset.alertRuleDelete) {
      const rule = AlertingState.rules.find(item => item.id === target.dataset.alertRuleDelete);
      if (rule) showModal({ title: '删除告警规则', message: `将删除规则“${rule.name}”。已触发告警会保留历史，但不再按该规则继续评估。`, type: 'danger', onConfirm: async () => { try { await http.delete(`/api/alerts/rules/${encodeURIComponent(rule.id)}`); showToast('告警规则已删除', 'success'); await loadAlerting(); } catch (error) { showToast(error.message, 'error'); } } });
    }
    if (target.dataset.alertChannelDelete) {
      const channel = AlertingState.channels.find(item => item.id === target.dataset.alertChannelDelete);
      if (channel) showModal({ title: '删除 Webhook 渠道', message: `将删除渠道“${channel.name}”。历史投递记录会保留，关联规则将停止向此渠道发送通知。`, type: 'danger', onConfirm: async () => { try { await http.delete(`/api/notifications/channels/${encodeURIComponent(channel.id)}`); showToast('Webhook 渠道已删除', 'success'); await loadAlerting(); } catch (error) { showToast(error.message, 'error'); } } });
    }
  });
}

function initAlerts() {
  if (AlertingState.initialized || !$('#alertingWorkspace')) return;
  AlertingState.initialized = true;
  renderAlertingHostOptions();
  resetAlertRuleForm();
  $('#btnRefreshAlerts').addEventListener('click', loadAlerting);
  $('#btnResetAlertRule').addEventListener('click', resetAlertRuleForm);
  $('#btnResetAlertChannel').addEventListener('click', resetAlertChannelForm);
  $('#alertRuleForm').addEventListener('submit', saveAlertRule);
  $('#alertChannelForm').addEventListener('submit', saveAlertChannel);
  $('#btnTestAlertChannel').addEventListener('click', () => testAlertChannel());
  $('#alertHistoryState').addEventListener('change', renderAlertHistory);
  $('#alertHistorySeverity').addEventListener('change', renderAlertHistory);
  bindAlertingListActions();
  EventBus.on('tab:changed', tab => { if (tab === 'monitor') loadAlerting(); });
  EventBus.on('auth:changed', authenticated => { if (authenticated) loadAlerting(); });
  EventBus.on('connection:changed', () => renderAlertingHostOptions($('#monitorHostSelect')?.value || ''));
  renderAlerting();
}
