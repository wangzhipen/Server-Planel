/**
 * Production operations overview. Aggregates existing connection, monitor and audit state without new APIs.
 */
const OpsOverviewState = { monitor: null, logs: { total: 0, failed: 0 }, refreshedAt: null };

function resetOpsOverviewUserState() {
  OpsOverviewState.monitor = null;
  OpsOverviewState.logs = { total: 0, failed: 0 };
  OpsOverviewState.refreshedAt = null;
  renderOpsOverview();
}

function opsHostIdentity(config) {
  if (!config?.host || !config?.username) return '';
  return `${config.username}@${config.host}:${Number(config.port || 22)}`;
}

function opsRiskLevel(monitor) {
  const values = [monitor?.cpuPercent, monitor?.memoryPercent, monitor?.diskPercent].map(value => value === null || value === undefined || value === '' ? NaN : Number(value)).filter(Number.isFinite);
  const auditFailureRate = OpsOverviewState.logs.total ? OpsOverviewState.logs.failed / OpsOverviewState.logs.total : 0;
  if (values.some(value => value >= 90) || auditFailureRate >= .25) return { className: 'critical', iconName: 'alert', label: '高风险' };
  if (values.some(value => value >= 80) || auditFailureRate >= .05) return { className: 'warning', iconName: 'alert', label: '需关注' };
  if (!values.length) return { className: AppState.connected ? 'waiting' : 'offline', iconName: AppState.connected ? 'clock' : 'close', label: AppState.connected ? '等待采样' : '未连接' };
  return { className: AppState.connected ? 'healthy' : 'offline', iconName: AppState.connected ? 'check' : 'close', label: AppState.connected ? '运行正常' : '未连接' };
}

function opsNetworkText(monitor) {
  if (!monitor) return '--';
  const toNumberOrNull = value => value === null || value === undefined || value === '' ? null : Number(value);
  const rx = toNumberOrNull(monitor.networkRxRate); const tx = toNumberOrNull(monitor.networkTxRate);
  if (!Number.isFinite(rx) && !Number.isFinite(tx)) return '等待采样';
  return `${Number.isFinite(rx) ? formatNetworkRate(rx) : '--'} / ${Number.isFinite(tx) ? formatNetworkRate(tx) : '--'}`;
}

function opsMetricState(value, refreshedAt) {
  const numeric = value === null || value === undefined || value === '' ? NaN : Number(value);
  if (!Number.isFinite(numeric)) return '等待采样';
  return refreshedAt ? '实时采样' : '已获取指标';
}

function opsMetric(label, value, unit, refreshedAt) {
  const numeric = value === null || value === undefined || value === '' ? NaN : Number(value);
  const risk = Number.isFinite(numeric) && numeric >= 90 ? ' critical' : Number.isFinite(numeric) && numeric >= 80 ? ' warning' : '';
  return `<div class="ops-metric${risk}"><span>${label}</span><strong>${Number.isFinite(numeric) ? `${numeric.toFixed(1)}${unit}` : '--'}</strong><small>${risk ? '阈值告警' : opsMetricState(value, refreshedAt)}</small></div>`;
}

function renderOpsOverview() {
  const container = $('#opsOverview');
  if (!container) return;
  const config = AppState.connected ? (AppState.sshConfig || {}) : {};
  const currentHost = opsHostIdentity(config);
  const monitor = OpsOverviewState.monitor?.source && OpsOverviewState.monitor.source !== currentHost ? null : OpsOverviewState.monitor?.data;
  const risk = opsRiskLevel(monitor);
  const network = opsNetworkText(monitor);
  const identity = config.host ? `${config.username || 'unknown'}@${config.host}:${config.port || 22}` : '请选择并测试一台主机';
  container.innerHTML = `<div class="ops-overview__bar"><div class="ops-overview__identity"><span class="ops-status ${risk.className}" aria-label="${risk.label}"><b>${uiIcon(risk.iconName)}</b>${risk.label}</span><strong>${escapeHtml(config.name || config.host || '未选择主机')}</strong><span>${escapeHtml(identity)}</span></div><div class="ops-overview__actions"><span class="ops-overview__time">${OpsOverviewState.refreshedAt ? `更新于 ${formatTime(OpsOverviewState.refreshedAt)}` : '等待首次采样'}</span><button class="btn btn-secondary btn-sm icon-label" id="btnRefreshOverview" title="刷新当前主机监控与审计摘要">${uiIcon('refresh')}<span>刷新</span></button></div></div><div class="ops-overview__metrics">${opsMetric('CPU', monitor?.cpuPercent, '%', OpsOverviewState.refreshedAt)}${opsMetric('内存', monitor?.memoryPercent, '%', OpsOverviewState.refreshedAt)}${opsMetric('磁盘', monitor?.diskPercent, '%', OpsOverviewState.refreshedAt)}<div class="ops-metric"><span>网络</span><strong>${escapeHtml(network)}</strong><small>${network === '等待采样' ? '等待第二个网络采样点' : '入站 / 出站'}</small></div><div class="ops-metric ${OpsOverviewState.logs.failed ? 'warning' : ''}"><span>审计失败</span><strong>${OpsOverviewState.logs.failed}</strong><small>${OpsOverviewState.logs.total ? `最近 ${OpsOverviewState.logs.total} 条记录` : '暂无日志'}</small></div></div>`;
  $('#btnRefreshOverview')?.addEventListener('click', async () => {
    const button = $('#btnRefreshOverview'); button.disabled = true; setIconButton(button, 'clock', '刷新中');
    try { if (AppState.connected) await loadMonitor(); await loadLogs({ resetPage: true }); }
    finally { button.disabled = false; button.innerHTML = `${uiIcon('refresh')}<span>刷新</span>`; }
  });
}

function initOpsOverview() {
  EventBus.on('connection:changed', connected => { if (!connected) resetOpsOverviewUserState(); else renderOpsOverview(); });
  EventBus.on('auth:changed', authenticated => { if (!authenticated) resetOpsOverviewUserState(); });
  EventBus.on('monitor:updated', payload => { const source = opsHostIdentity(payload?.source); const sample = payload?.sample || {}; OpsOverviewState.monitor = { data: { ...(payload?.data || {}), networkRxRate: sample.networkRxRate ?? null, networkTxRate: sample.networkTxRate ?? null }, source }; OpsOverviewState.refreshedAt = payload?.data?.sampledAt || new Date().toISOString(); renderOpsOverview(); });
  EventBus.on('logs:updated', data => { OpsOverviewState.logs = { total: Number(data?.total) || 0, failed: Number(data?.failed) || 0 }; renderOpsOverview(); });
  renderOpsOverview();
}
