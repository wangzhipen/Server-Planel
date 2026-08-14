/** 服务器实时监控面板：多主机轮询与 SVG 趋势图。 */
let monitorTimer = null;
let monitorCountdownTimer = null;

function stopMonitorPolling() {
  if (monitorTimer) clearInterval(monitorTimer);
  if (monitorCountdownTimer) clearInterval(monitorCountdownTimer);
  monitorTimer = null;
  monitorCountdownTimer = null;
}
function activateMonitorPolling() {
  stopMonitorPolling();
  if (MonitorState.view !== 'realtime') return;
  let seconds = Math.round(APP_CONFIG.monitor.refreshInterval / 1000);
  loadMonitor();
  monitorTimer = setInterval(() => {
    seconds = Math.round(APP_CONFIG.monitor.refreshInterval / 1000);
    loadMonitor();
  }, APP_CONFIG.monitor.refreshInterval);
  monitorCountdownTimer = setInterval(() => {
    if (!monitorLoading && seconds > 0) {
      seconds -= 1;
      $('#monitorStatus').textContent = `更新于 ${new Date().toLocaleTimeString()} · ${seconds} 秒后自动刷新`;
    }
  }, 1000);
}
function deactivateMonitorPolling() { stopMonitorPolling(); MonitorState.generation += 1; }
let monitorLoading = false;

const MonitorState = {
  selectedHostId: '',
  config: null,
  history: new Map(),
  generation: 0,
  range: 'realtime',
  view: 'realtime',
  setConfig(id, config) { this.generation += 1; this.selectedHostId = id || ''; this.config = config || null; populateMonitorHosts(); },
  async currentConfig() {
    if (this.selectedHostId) {
      const metadata = HostStore.list().find(host => host.id === this.selectedHostId);
      if (metadata?.monitorBackend === 'prometheus') { this.config = metadata; return this.config; }
      this.config = await HostStore.config(this.selectedHostId);
    }
    const hasCredential = cfg => Boolean(cfg?.password || cfg?.privateKey);
    if (this.config && hasCredential(this.config)) return this.config;
    const fallback = AppState.sshConfig || {};
    if (hasCredential(fallback)) return fallback;
    const saved = HostStore.list().find(host => host.host === fallback.host && Number(host.port) === Number(fallback.port || 22) && host.username === fallback.username);
    if (saved) {
      this.selectedHostId = saved.id;
      this.config = await HostStore.config(saved.id);
      populateMonitorHosts();
      return this.config;
    }
    return this.config || fallback;
  },
  key() { return this.selectedHostId || this.config?.host || AppState.sshConfig.host || 'current'; },
  samples() { const key = this.key(); if (!this.history.has(key)) this.history.set(key, []); return this.history.get(key); },
};

function activateMonitorWorkspace(view = 'realtime') {
  const next = ['realtime', 'history', 'alerts'].includes(view) ? view : 'realtime';
  MonitorState.view = next;
  $$('.monitor-workspace-tabs [data-monitor-view]').forEach(button => button.classList.toggle('active', button.dataset.monitorView === next));
  const metrics = $('#monitorMetricsWorkspace');
  const alerts = $('#alertingWorkspace');
  if (metrics) metrics.hidden = next === 'alerts';
  if (alerts) alerts.hidden = next !== 'alerts';
  if (next === 'alerts') {
    stopMonitorPolling();
    if (typeof loadAlerting === 'function') loadAlerting();
    return;
  }
  if (next === 'history') {
    stopMonitorPolling();
    setMonitorRange(MonitorState.range === 'realtime' ? '1h' : MonitorState.range);
    return;
  }
  MonitorState.range = 'realtime';
  $$('.monitor-range').forEach(button => button.classList.toggle('active', button.dataset.monitorRange === 'realtime'));
  if (PanelRouter?.current?.()?.route === 'monitor') activateMonitorPolling();
}

function monitorHostId() { return MonitorState.selectedHostId || MonitorState.config?.hostId || AppState.activeHostId || ''; }

function setMonitorRange(range) {
  MonitorState.range = range;
  $$('.monitor-range').forEach(button => button.classList.toggle('active', button.dataset.monitorRange === range));
  loadMonitor();
}

function setMonitorHistoryState(message = '', type = '') {
  const state = $('#monitorHistoryState');
  if (!state) return;
  state.hidden = !message;
  state.className = `monitor-history-state ${type}`.trim();
  state.textContent = message;
}

function monitorSummaryValue(metric, formatter) {
  if (!metric || !Number.isFinite(metric.current)) return '-';
  return formatter(metric.current);
}

function renderMonitorSummary(summary) {
  const grid = $('#monitorSummaryGrid');
  if (!grid) return;
  const metrics = [
    ['CPU', summary.cpu, value => `${value.toFixed(1)}%`], ['内存', summary.memory, value => `${value.toFixed(1)}%`],
    ['入站', summary.networkRx, formatNetworkRate], ['出站', summary.networkTx, formatNetworkRate],
  ];
  grid.hidden = !metrics.some(([, metric]) => Number.isFinite(metric?.current));
  grid.innerHTML = metrics.map(([label, metric, format]) => `<div class="monitor-summary-item"><span>${escapeHtml(label)}</span><strong>${escapeHtml(monitorSummaryValue(metric, format))}</strong><small>均值 ${escapeHtml(Number.isFinite(metric?.avg) ? format(metric.avg) : '-')} · 峰值 ${escapeHtml(Number.isFinite(metric?.max) ? format(metric.max) : '-')}</small></div>`).join('');
}

function renderAnalysisList(selector, rows, renderRow, emptyText) {
  const target = $(selector);
  if (!target) return;
  target.innerHTML = rows?.length ? rows.map(renderRow).join('') : `<p class="monitor-analysis-empty">${escapeHtml(emptyText)}</p>`;
}

function renderMonitorAnalysis({ disks = [], cpu = [], memory = [], events = [] } = {}) {
  const analysis = $('#monitorAnalysis');
  if (analysis) analysis.hidden = false;
  renderAnalysisList('#monitorDiskRanking', disks, disk => `<div class="monitor-analysis-row"><strong title="${escapeHtml(disk.mountPoint)}">${escapeHtml(disk.mountPoint)}</strong><span>${escapeHtml(formatSize(Number(disk.usedBytes) || 0))} / ${escapeHtml(formatSize(Number(disk.totalBytes) || 0))} · ${escapeHtml(Number.isFinite(Number(disk.usagePercent)) ? `${Number(disk.usagePercent).toFixed(1)}%` : '-')}</span></div>`, '暂无磁盘历史数据');
  const processRow = item => `<div class="monitor-analysis-row"><strong title="${escapeHtml(item.name)}">${escapeHtml(item.name)} <span>${escapeHtml(item.user || '')}</span></strong><span>${escapeHtml(Number.isFinite(Number(item.cpuPercent)) ? `${Number(item.cpuPercent).toFixed(1)}% CPU` : Number.isFinite(Number(item.cpuSeconds)) ? `累计 CPU ${Number(item.cpuSeconds).toFixed(1)}s` : formatSize(Number(item.memoryBytes) || 0))}</span></div>`;
  renderAnalysisList('#monitorCpuProcesses', cpu, processRow, '按需刷新后显示 CPU Top');
  renderAnalysisList('#monitorMemoryProcesses', memory, item => `<div class="monitor-analysis-row"><strong title="${escapeHtml(item.name)}">${escapeHtml(item.name)} <span>${escapeHtml(item.user || '')}</span></strong><span>${escapeHtml(formatSize(Number(item.memoryBytes) || 0))}</span></div>`, '按需刷新后显示内存 Top');
  renderAnalysisList('#monitorEvents', events, event => `<div class="monitor-analysis-row monitor-event-row ${escapeHtml(event.severity || '')}"><span>${escapeHtml(formatTime(event.occurredAt))}</span><strong>${escapeHtml(event.message)}</strong><span>${escapeHtml(event.eventType === 'collection_recovered' ? '已恢复' : '采集失败')}</span></div>`, '暂无监控异常事件');
}

async function loadMonitorAnalysis(hostId) {
  if (!hostId) return;
  const host = HostStore.list().find(item => item.id === hostId);
  try {
    const requests = [
      http.get(`/api/hosts/${encodeURIComponent(hostId)}/monitor/disks`),
      http.get(`/api/hosts/${encodeURIComponent(hostId)}/monitor/events`),
    ];
    requests.splice(1, 0, http.get(`/api/hosts/${encodeURIComponent(hostId)}/monitor/processes?sort=cpu&limit=10`), http.get(`/api/hosts/${encodeURIComponent(hostId)}/monitor/processes?sort=memory&limit=10`));
    const [diskData, ...rest] = await Promise.all(requests);
    const eventData = rest.at(-1) || {};
    const cpuData = rest[0];
    const memoryData = rest[1];
    renderMonitorAnalysis({ disks: diskData.disks || [], cpu: cpuData.processes || [], memory: memoryData.processes || [], events: eventData.events || [] });
    if (host?.connectionMode === 'agent' && !cpuData.available && !memoryData.available) {
      const unavailable = 'Agent 尚未上报进程快照，请升级或重启 Agent 后重试';
      const cpu = $('#monitorCpuProcesses'); const memory = $('#monitorMemoryProcesses');
      if (cpu) cpu.innerHTML = `<p class="monitor-analysis-empty">${unavailable}</p>`;
      if (memory) memory.innerHTML = `<p class="monitor-analysis-empty">${unavailable}</p>`;
    }
  } catch (error) {
    renderMonitorAnalysis();
    showToast(error.message || '资源分析加载失败', 'error');
  }
}

async function loadMonitorHistory() {
  const generation = MonitorState.generation;
  const hostId = monitorHostId();
  if (!hostId) {
    setMonitorHistoryState('当前连接尚未保存为主机，历史数据仅对已保存主机可用。', '');
    renderMonitorSummary({}); renderMonitorChart([]); $('#monitorAnalysis').hidden = true;
    return;
  }
  setMonitorHistoryState('正在加载历史监控数据…');
  try {
    const [historyData, summaryData] = await Promise.all([
      http.get(`/api/hosts/${encodeURIComponent(hostId)}/monitor/history?range=${encodeURIComponent(MonitorState.range)}`),
      http.get(`/api/hosts/${encodeURIComponent(hostId)}/monitor/summary?range=${encodeURIComponent(MonitorState.range)}`),
    ]);
    if (generation !== MonitorState.generation || hostId !== monitorHostId()) return;
    const points = (historyData.points || []).map(point => ({ time: point.timestamp, cpu: Number(point.cpu?.avg), memory: Number(point.memory?.avg), disk: null, networkRxRate: Number(point.networkRx?.avg), networkTxRate: Number(point.networkTx?.avg) }));
    renderMonitorSummary(summaryData.summary || {}); renderMonitorChart(points);
    setMonitorHistoryState(points.length ? `${historyData.range} 共 ${points.length} 个聚合点，数据由服务端历史库提供。` : '暂无历史监控数据，后台采样完成后将在此显示。');
    await loadMonitorAnalysis(hostId);
  } catch (error) {
    renderMonitorSummary({}); renderMonitorChart([]); $('#monitorAnalysis').hidden = true;
    setMonitorHistoryState(error.message || '历史监控数据加载失败', 'error');
  }
}

function resetMonitorConnectionState(statusText = '请先测试连接') {
  MonitorState.generation += 1;
  MonitorState.selectedHostId = '';
  MonitorState.config = null;
  MonitorState.history.clear();
  monitorLoading = false;
  stopMonitorPolling();
  const grid = $('#monitorGrid');
  if (grid) grid.textContent = '';
  const status = $('#monitorStatus');
  if (status) status.textContent = statusText;
  renderMonitorChart([]);
  renderMonitorSummary({}); setMonitorHistoryState(''); $('#monitorAnalysis')?.setAttribute('hidden', '');
  populateMonitorHosts();
}

function resetMonitorUserState() { resetMonitorConnectionState('请先登录'); }

function renderMonitorLoading() { $('#monitorGrid').innerHTML = Array.from({ length: 6 }, () => '<div class="monitor-card"><div class="skeleton skeleton-line"></div><div class="skeleton skeleton-line monitor-skeleton-value"></div></div>').join(''); }

function populateMonitorHosts() {
  const select = $('#monitorHostSelect');
  if (!select) return;
  const current = MonitorState.selectedHostId;
  select.innerHTML = '<option value="">当前连接</option>' + HostStore.list().map(host => `<option value="${escapeHtml(host.id)}">${escapeHtml(host.name)}</option>`).join('');
  select.value = current;
}

function monitorSampleView(data = {}) {
  const cpu = data.cpu || {};
  const memory = data.memory || {};
  const disks = Array.isArray(data.disks) ? data.disks : [];
  const networks = Array.isArray(data.networks) ? data.networks : [];
  const diskPercent = data.diskPercent ?? (disks.length ? Math.max(...disks.map(item => Number(item.usagePercent ?? item.usage)).filter(Number.isFinite)) : null);
  return { ...data,
    cpuPercent: data.cpuPercent ?? cpu.usage,
    memoryPercent: data.memoryPercent ?? memory.usage,
    memoryUsedBytes: data.memoryUsedBytes ?? memory.used,
    memoryTotalBytes: data.memoryTotalBytes ?? memory.total,
    diskPercent,
    load1: data.load1 ?? data.load?.load1,
    load5: data.load5 ?? data.load?.load5,
    load15: data.load15 ?? data.load?.load15,
    uptimeSeconds: data.uptimeSeconds ?? data.system?.uptime,
    processCount: data.processCount ?? data.system?.processCount ?? (Array.isArray(data.processes) ? data.processes.length : null),
    processes: data.processes ?? data.processTop,
    sampledAt: data.sampledAt ?? data.timestamp ?? data.collectedAt,
    networkRxBytesPerSec: data.networkRxBytesPerSec ?? networks.reduce((sum, item) => sum + (Number(item.rxBytesPerSec) || 0), 0),
    networkTxBytesPerSec: data.networkTxBytesPerSec ?? networks.reduce((sum, item) => sum + (Number(item.txBytesPerSec) || 0), 0),
  };
}

function appendMonitorSample(data) {
  data = monitorSampleView(data);
  const samples = MonitorState.samples();
  const previous = samples[samples.length - 1];
  const numericOrNull = value => { if (value === null || value === undefined || value === '') return null; const number = Number(value); return Number.isFinite(number) ? number : null; };
  const time = data.sampledAt || new Date().toISOString();
  const currentTimestamp = Date.parse(time);
  const previousTimestamp = previous ? Date.parse(previous.time) : NaN;
  const intervalSeconds = Number.isFinite(currentTimestamp) && Number.isFinite(previousTimestamp)
    ? Math.max(1, (currentTimestamp - previousTimestamp) / 1000) : null;
  const networkRxBytes = numericOrNull(data.networkRxBytes);
  const networkTxBytes = numericOrNull(data.networkTxBytes);
  const rate = (current, before) => {
    if (!Number.isFinite(intervalSeconds) || !Number.isFinite(current) || !Number.isFinite(before)) return null;
    const delta = current - before;
    return delta >= 0 ? delta / intervalSeconds : null;
  };
  const sample = {
    time,
    cpu: numericOrNull(data.cpuPercent),
    memory: numericOrNull(data.memoryPercent),
    disk: numericOrNull(data.diskPercent),
    networkRxBytes,
    networkTxBytes,
    networkRxRate: numericOrNull(data.networkRxRate) ?? rate(networkRxBytes, previous?.networkRxBytes),
    networkTxRate: numericOrNull(data.networkTxRate) ?? rate(networkTxBytes, previous?.networkTxBytes),
  };
  samples.push(sample);
  if (samples.length > 30) samples.splice(0, samples.length - 30);
  if (previous) ['cpu', 'memory', 'disk'].forEach(key => {
    const trend = document.querySelector(`[data-trend="${key}"]`);
    if (!trend || !Number.isFinite(samples.at(-1)[key]) || !Number.isFinite(previous[key])) return;
    const delta = samples.at(-1)[key] - previous[key];
    trend.className = `metric-trend ${delta > 0.1 ? 'up' : delta < -0.1 ? 'down' : 'flat'}`;
    trend.textContent = delta > 0.1 ? '▲ 上升' : delta < -0.1 ? '▼ 下降' : '— 稳定';
  });
  renderMonitorChart(samples);
  return sample;
}

function renderMonitorChart(samples = []) {
  const charts = [
    { id: 'monitorTrendCpu', status: 'monitorTrendCpuStatus', series: [{ key: 'cpu', className: 'cpu', label: 'CPU' }], max: 100, axis: value => `${value}%` },
    { id: 'monitorTrendMemory', status: 'monitorTrendMemoryStatus', series: [{ key: 'memory', className: 'memory', label: '内存' }], max: 100, axis: value => `${value}%` },
    { id: 'monitorTrendDisk', status: 'monitorTrendDiskStatus', series: [{ key: 'disk', className: 'disk', label: '磁盘' }], max: 100, axis: value => `${value}%` },
    { id: 'monitorTrendNetwork', status: 'monitorTrendNetworkStatus', series: [{ key: 'networkRxRate', className: 'network-rx', label: '入站' }, { key: 'networkTxRate', className: 'network-tx', label: '出站' }], axis: formatNetworkRate },
  ];
  const width = 720; const height = 205; const left = 48; const right = 12; const top = 14; const bottom = 28;
  const plotWidth = width - left - right; const plotHeight = height - top - bottom;
  const exponentialEase = (t, delta) => {
    const strength = 3.2;
    if (Math.abs(delta) < 0.001) return t;
    if (delta > 0) return (Math.exp(strength * t) - 1) / (Math.exp(strength) - 1);
    return 1 - ((Math.exp(strength * (1 - t)) - 1) / (Math.exp(strength) - 1));
  };
  const niceMax = value => {
    if (!Number.isFinite(value) || value <= 0) return 1;
    const magnitude = 10 ** Math.floor(Math.log10(value));
    const normalized = value / magnitude;
    const step = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
    return step * magnitude;
  };
  const exponentialPath = (key, y, yMax) => {
    const points = samples.map((sample, index) => ({ sample, index })).filter(point => Number.isFinite(point.sample[key]));
    const x = index => left + (samples.length <= 1 ? plotWidth / 2 : (index / (samples.length - 1)) * plotWidth);
    if (!points.length) return '';
    const clamp = value => Math.max(0, Math.min(yMax, value));
    if (points.length === 1) { const px = x(points[0].index).toFixed(1); const py = y(clamp(points[0].sample[key])).toFixed(1); return `M ${px} ${py}`; }
    let path = `M ${x(points[0].index).toFixed(1)} ${y(clamp(points[0].sample[key])).toFixed(1)}`;
    for (let index = 0; index < points.length - 1; index += 1) {
      const start = clamp(points[index].sample[key]); const end = clamp(points[index + 1].sample[key]);
      const startY = y(start); const endY = y(end); const delta = end - start;
      const y1 = startY + (endY - startY) * exponentialEase(1 / 3, delta);
      const y2 = startY + (endY - startY) * exponentialEase(2 / 3, delta);
      const x0 = x(points[index].index); const x3 = x(points[index + 1].index); const dx = (x3 - x0) / 3;
      path += ` C ${(x0 + dx).toFixed(1)} ${y1.toFixed(1)}, ${(x3 - dx).toFixed(1)} ${y2.toFixed(1)}, ${x3.toFixed(1)} ${endY.toFixed(1)}`;
    }
    return path;
  };
  charts.forEach(chart => {
    const svg = $(`#${chart.id}`);
    if (!svg) return;
    const valid = samples.filter(sample => chart.series.some(series => Number.isFinite(sample[series.key])));
    const values = chart.series.flatMap(series => samples.map(sample => sample[series.key])).filter(Number.isFinite);
    const yMax = chart.max || niceMax(Math.max(...values, 0));
    const y = value => top + (1 - Math.max(0, Math.min(yMax, Number.isFinite(value) ? value : 0)) / yMax) * plotHeight;
    const gridValues = chart.max ? [0, 25, 50, 75, 100] : [0, yMax * .25, yMax * .5, yMax * .75, yMax];
    const grid = gridValues.map(value => `<line class="chart-grid-line" x1="${left}" y1="${y(value).toFixed(1)}" x2="${width - right}" y2="${y(value).toFixed(1)}"></line><text class="chart-axis-label" x="4" y="${(y(value) + 4).toFixed(1)}">${escapeHtml(chart.axis(value))}</text>`).join('');
    const paths = chart.series.map(series => `<path class="chart-line ${series.className}" d="${exponentialPath(series.key, y, yMax)}"></path>`).join('');
    const hoverDots = chart.series.map(series => `<circle class="chart-hover-dot ${series.className}" data-hover-series="${series.key}" cx="0" cy="0" r="4" hidden></circle>`).join('');
    svg.innerHTML = `${grid}${paths}<g class="chart-hover-layer" hidden><line class="chart-crosshair" x1="0" y1="${top}" x2="0" y2="${height - bottom}"></line>${hoverDots}</g><rect class="monitor-chart-hitarea" x="${left}" y="${top}" width="${plotWidth}" height="${plotHeight}" tabindex="0" role="application" aria-label="移动鼠标查看采样详情"></rect>`;
    svg.__monitorChartModel = { samples, chart, width, height, left, top, plotWidth, plotHeight, y };
    bindMonitorChartTooltip(svg);
    const status = $(`#${chart.status}`);
    if (status) status.textContent = valid.length ? `${valid.length} 个采样点 · 最近 ${new Date(valid[valid.length - 1].time).toLocaleTimeString()}` : '等待采样';
  });
}

function bindMonitorChartTooltip(svg) {
  if (svg.__monitorTooltipBound) return;
  svg.__monitorTooltipBound = true;
  let pendingEvent = null;
  let frame = 0;
  const requestFrame = callback => typeof window !== 'undefined' && typeof window.requestAnimationFrame === 'function'
    ? window.requestAnimationFrame(callback) : setTimeout(callback, 0);
  const cancelFrame = handle => {
    if (!handle) return;
    if (typeof window !== 'undefined' && typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(handle);
    else clearTimeout(handle);
  };
  const hide = () => {
    pendingEvent = null;
    cancelFrame(frame);
    frame = 0;
    const tooltip = $(`#${svg.id}Tooltip`);
    const layer = svg.querySelector('.chart-hover-layer');
    if (tooltip) tooltip.hidden = true;
    if (layer) layer.hidden = true;
  };
  const render = event => {
    const model = svg.__monitorChartModel;
    if (!model?.samples.length) return hide();
    const geometry = svg.__monitorChartGeometry || (() => {
      const rect = svg.getBoundingClientRect();
      const card = svg.closest('.monitor-trend-card');
      const cardRect = card ? card.getBoundingClientRect() : null;
      const tooltip = $(`#${svg.id}Tooltip`);
      const value = { rect, cardRect, tooltipWidth: tooltip?.offsetWidth || 190 };
      svg.__monitorChartGeometry = value;
      return value;
    })();
    const { rect } = geometry;
    if (!rect.width || !rect.height) return;
    const pointerX = Math.max(model.left, Math.min(model.left + model.plotWidth, ((event.clientX - rect.left) / rect.width) * model.width));
    const index = model.samples.length <= 1 ? 0 : Math.round(((pointerX - model.left) / model.plotWidth) * (model.samples.length - 1));
    const sample = model.samples[Math.max(0, Math.min(model.samples.length - 1, index))];
    const x = model.left + (model.samples.length <= 1 ? model.plotWidth / 2 : (index / (model.samples.length - 1)) * model.plotWidth);
    const layer = svg.querySelector('.chart-hover-layer');
    if (layer) {
      layer.hidden = false;
      const line = layer.querySelector('.chart-crosshair');
      if (line) line.setAttribute('x1', x.toFixed(1));
      if (line) line.setAttribute('x2', x.toFixed(1));
      model.chart.series.forEach(series => {
        const dot = layer.querySelector(`[data-hover-series="${series.key}"]`);
        const value = Number(sample[series.key]);
        if (!dot) return;
        if (!Number.isFinite(value)) { dot.hidden = true; return; }
        dot.hidden = false; dot.setAttribute('cx', x.toFixed(1)); dot.setAttribute('cy', model.y(value).toFixed(1));
      });
    }
    const tooltip = $(`#${svg.id}Tooltip`);
    if (!tooltip) return;
    const time = new Date(sample.time).toLocaleTimeString();
    const formatValue = (series, value) => Number.isFinite(value) ? (series.key.includes('Rate') ? formatNetworkRate(value) : `${value.toFixed(1)}%`) : '--';
    tooltip.textContent = `${time}\n${model.chart.series.map(series => `${series.label} ${formatValue(series, Number(sample[series.key]))}`).join('  ')}`;
    tooltip.hidden = false;
    const { cardRect } = geometry;
    if (!cardRect) return;
    const xInCard = (x / model.width) * rect.width + (rect.left - cardRect.left);
    const tooltipWidth = geometry.tooltipWidth;
    tooltip.style.left = `${Math.max(8, Math.min(cardRect.width - tooltipWidth - 8, xInCard - tooltipWidth / 2))}px`;
    tooltip.style.top = `${Math.max(8, rect.top - cardRect.top + 8)}px`;
  };
  const schedule = event => {
    pendingEvent = event;
    if (frame) return;
    frame = requestFrame(() => {
      frame = 0;
      const nextEvent = pendingEvent;
      pendingEvent = null;
      if (nextEvent) render(nextEvent);
    });
  };
  svg.addEventListener('pointermove', schedule);
  svg.addEventListener('pointerdown', schedule);
  svg.addEventListener('pointerleave', event => { if (event.pointerType === 'mouse') hide(); });
  svg.addEventListener('blur', hide);
  if (typeof window !== 'undefined') window.addEventListener('resize', () => { delete svg.__monitorChartGeometry; });
}

function formatNetworkRate(value) {
  if (!Number.isFinite(value)) return '暂无';
  const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
  let amount = Math.max(0, value); let unit = 0;
  while (amount >= 1024 && unit < units.length - 1) { amount /= 1024; unit += 1; }
  return `${amount >= 10 || unit === 0 ? amount.toFixed(0) : amount.toFixed(1)} ${units[unit]}`;
}

function monitorGaugePercent(type, value) {
  const numeric = Number(value);
  if (type === 'cpu' || type === 'memory' || type === 'disk') return Number.isFinite(numeric) ? Math.max(0, Math.min(100, numeric)) : 0;
  if (type === 'load') return Number.isFinite(numeric) ? Math.max(0, Math.min(100, numeric * 25)) : 0;
  if (type === 'processes') return Number.isFinite(numeric) ? Math.max(0, Math.min(100, (numeric / 300) * 100)) : 0;
  if (type === 'uptime') {
    const { days, hours, minutes } = parseUptimeDuration(value);
    return ((days * 1440 + hours * 60 + minutes) % 1440) / 14.4;
  }
  return 0;
}

function parseUptimeDuration(value) {
  const text = String(value || '').toLowerCase();
  const weeksMatch = text.match(/(\d+)\s+weeks?/);
  const daysMatch = text.match(/(\d+)\s+days?/);
  const hoursMatch = text.match(/(\d+)\s+hours?/);
  const minutesMatch = text.match(/(\d+)\s+minutes?/);
  const days = Number(daysMatch?.[1] || 0) + Number(weeksMatch?.[1] || 0) * 7;
  let hours = Number(hoursMatch?.[1] || 0);
  let minutes = Number(minutesMatch?.[1] || 0);
  const clock = text.match(/\bup\s+(?:\d+\s+days?,?\s+)?(\d{1,2}):(\d{2})\b/);
  if (clock) { hours += Number(clock[1]); minutes += Number(clock[2]); }
  return { days, hours, minutes, matched: Boolean(weeksMatch || daysMatch || hoursMatch || minutesMatch || clock) };
}

function formatUptimeZh(value) {
  if (!value || value === '-') return '未知';
  const { days, hours, minutes, matched } = parseUptimeDuration(value);
  if (!matched) return '未知';
  const parts = [];
  if (days) parts.push(`${days}天`);
  if (hours) parts.push(`${hours}小时`);
  if (minutes || !parts.length) parts.push(`${minutes}分钟`);
  return parts.join('');
}

function renderMonitorCards(data) {
  data = monitorSampleView(data);
  const alerts = [['CPU', data.cpuPercent], ['内存', data.memoryPercent], ['磁盘', data.diskPercent]].filter(([, value]) => Number(value) >= 80);
  const summary = $('#monitorAlertSummary');
  if (summary) { summary.className = `monitor-alert-summary ${alerts.some(([, value]) => Number(value) >= 90) ? 'critical' : alerts.length ? 'warning' : 'healthy'}`; summary.textContent = alerts.length ? `${alerts.map(([label, value]) => `${label} ${Number(value).toFixed(1)}%`).join('，')}，请优先检查峰值和相关进程。` : '资源指标处于正常阈值内；可通过趋势图定位短时波动。'; }
  const cards = [
    ['CPU 使用率', data.cpuPercent, '%', 'cpu'], ['内存使用率', data.memoryPercent, '%', 'memory'], ['磁盘使用率', data.diskPercent, '%', 'disk'],
    ['系统负载', data.load1, '', 'load'], ['运行时间', data.uptime, '', 'uptime'], ['进程数', data.processes, '', 'processes'],
  ];
  const circumference = 2 * Math.PI * 34;
  $('#monitorGrid').innerHTML = cards.map(([label, value, unit, type]) => {
    const percent = monitorGaugePercent(type, value);
    const offset = circumference * (1 - percent / 100);
    const badge = type === 'uptime' ? '累计' : type === 'processes' ? '数量' : '实时';
    const displayValue = type === 'uptime' ? formatUptimeZh(value) : `${String(value ?? '-')}${unit}`;
    return `<div class="monitor-card monitor-card-gauge ${type}"><div class="monitor-card-gauge-head"><span>${escapeHtml(label)}</span><b class="metric-trend ${type === 'load' || type === 'processes' ? 'flat' : ''}" data-trend="${type}">${badge}</b></div><div class="metric-gauge"><svg viewBox="0 0 80 80" aria-hidden="true"><circle class="metric-gauge-track" cx="40" cy="40" r="34"></circle><circle class="metric-gauge-value" cx="40" cy="40" r="34" stroke-dasharray="${circumference.toFixed(2)}" stroke-dashoffset="${offset.toFixed(2)}"></circle></svg><strong>${escapeHtml(displayValue)}</strong></div></div>`;
  }).join('');
}

async function loadMonitor() {
  if (monitorLoading || !AppState.isAuthenticated) return;
  const currentHost = HostStore.list().find(host => host.id === monitorHostId());
  if (currentHost?.connectionMode === 'agent') {
    if (MonitorState.range !== 'realtime') { await loadMonitorHistory(); return; }
    const generation = MonitorState.generation;
    monitorLoading = true; renderMonitorLoading(); $('#monitorStatus').textContent = '正在读取 Agent 最新心跳…';
    try {
      const status = await http.get(`/api/hosts/${encodeURIComponent(currentHost.id)}/monitor/current`);
      if (generation !== MonitorState.generation || !AppState.isAuthenticated) return;
      if (!status?.metrics) { setMonitorHistoryState('Agent 尚未上报监控样本，请确认 Agent 服务已运行。'); $('#monitorStatus').textContent = '等待 Agent 首次心跳'; return; }
      renderMonitorCards(status.sample || status.metrics); const sample = appendMonitorSample(status.sample || status.metrics); renderMonitorSummary({}); setMonitorHistoryState(status.realtime === false ? 'Agent 离线，显示最后样本' : ''); $('#monitorAnalysis').hidden = true;
      EventBus.emit('monitor:updated', { data: status.sample || status.metrics, sample, source: { host: currentHost.host, hostId: currentHost.id, collectorType: status.source || 'agent' } });
      $('#monitorStatus').textContent = `${status.realtime === false ? 'Agent 离线，最后样本 ' : 'Agent 已更新 '}${new Date((status.sample || status.metrics)?.timestamp || (status.sample || status.metrics)?.sampledAt || Date.now()).toLocaleTimeString()} · ${Math.round(APP_CONFIG.monitor.refreshInterval / 1000)} 秒后刷新`;
    } catch (error) { $('#monitorStatus').textContent = 'Agent 监控更新失败'; showToast(error.message, 'error'); }
    finally { monitorLoading = false; }
    return;
  }
  if (MonitorState.range !== 'realtime') { await loadMonitorHistory(); return; }
  const generation = MonitorState.generation;
  monitorLoading = true; renderMonitorLoading(); $('#monitorStatus').textContent = '正在更新…';
  try {
    const cfg = await MonitorState.currentConfig();
    if (generation !== MonitorState.generation || !AppState.isAuthenticated) return;
    if (!cfg?.host) throw new Error('请先测试连接或选择一个主机');
    if (cfg.monitorBackend === 'none') { $('#monitorStatus').textContent = '该主机未启用监控'; setMonitorHistoryState('该主机未启用监控。请在主机配置中选择 SSH、Prometheus 或自动采样。'); $('#monitorAnalysis').hidden = true; return; }
    if (!cfg.hostId && cfg.monitorBackend !== 'prometheus' && (!cfg.username || (!cfg.password && !cfg.privateKey))) throw new Error('SSH 凭据未验证，请先测试连接或从主机列表打开');
    const hostId = cfg.hostId || MonitorState.selectedHostId;
    const connectionTicket = hostId ? await HostStore.issueTicket(hostId, 'monitor') : AppState.connectionTicket;
    const data = await http.post('/api/server-stats', { hostId, connectionTicket });
    if (generation !== MonitorState.generation || !AppState.isAuthenticated) return;
    renderMonitorCards(data); const sample = appendMonitorSample(data); renderMonitorSummary({}); setMonitorHistoryState(''); $('#monitorAnalysis').hidden = true; EventBus.emit('monitor:updated', { data, sample, source: { host: cfg.host, port: Number(cfg.port || 22), username: cfg.username, hostId: MonitorState.selectedHostId } });
    $('#monitorStatus').textContent = `更新于 ${new Date(data.sampledAt || Date.now()).toLocaleTimeString()} · ${Math.round(APP_CONFIG.monitor.refreshInterval / 1000)} 秒后自动刷新`;
  } catch (error) { $('#monitorStatus').textContent = '更新失败'; showToast(error.message, 'error'); }
  finally { monitorLoading = false; }
}

function initMonitor() {
  if (!$('#monitorAlertSummary')) { const summary = document.createElement('div'); summary.id = 'monitorAlertSummary'; summary.className = 'monitor-alert-summary'; summary.textContent = '等待监控采样'; $('#monitorGrid').before(summary); }
  $('#btnRefreshMonitor').addEventListener('click', loadMonitor);
  $('#btnRefreshMonitorAnalysis')?.addEventListener('click', () => loadMonitorAnalysis(monitorHostId()));
  $$('.monitor-range').forEach(button => button.addEventListener('click', () => setMonitorRange(button.dataset.monitorRange)));
  $$('.monitor-workspace-tabs [data-monitor-view]').forEach(button => button.addEventListener('click', () => activateMonitorWorkspace(button.dataset.monitorView)));
  $('#monitorHostSelect').addEventListener('change', event => { try { HostContext.setCurrentHost(event.target.value, 'monitor-selector'); } catch (error) { showToast(error.message, 'error'); } });
  populateMonitorHosts(); renderMonitorChart();
  EventBus.on('connection:changed', connected => { if (!connected) { resetMonitorConnectionState(); return; } if (!MonitorState.selectedHostId) MonitorState.config = AppState.sshConfig; populateMonitorHosts(); loadMonitor(); });
  EventBus.on('host:changed', async payload => { if (!payload?.hostId || payload.hostId === MonitorState.selectedHostId) return; MonitorState.setConfig(payload.hostId, null); try { MonitorState.config = await HostStore.config(payload.hostId); } catch (error) { showToast(error.message, 'error'); return; } if (PanelRouter?.current?.()?.route === 'monitor') loadMonitor(); });
}
