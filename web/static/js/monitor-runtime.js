// Page runtime for the Go-rendered /monitor workspace. It keeps the V4 API
// contract (/api/v4/hosts/{id}/monitor/current and /monitor/history) and
// reuses the formal UI rendering from js/monitor.js: SVG gauge rings, summary
// grid, and bezier trend charts with the original series colors (cpu #f97316,
// memory #6366f1, disk #22c55e, rx #0ea5e9, tx #14b8a6 via chart-* classes).
(() => {
  const root = document.querySelector('[data-v4-monitor]');
  if (!root) return;
  const hostId = root.dataset.hostId || '';
  const byId = (id) => document.getElementById(id);
  const escapeHtml = (value) => String(value ?? '').replace(/[&<>"']/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[character]);
  const setStatus = (text) => { const node = byId('monitorStatus'); if (node) node.textContent = text; };
  const REFRESH_SECONDS = 10;
  const CIRCUMFERENCE = 2 * Math.PI * 34;
  const state = { view: 'realtime', range: 'realtime', samples: [], timer: null, countdownTimer: null, countdown: REFRESH_SECONDS, lastUpdated: '', loading: false };

  const formatNetworkRate = (value) => {
    if (!Number.isFinite(value)) return '暂无';
    const units = ['B/s', 'KB/s', 'MB/s', 'GB/s'];
    let amount = Math.max(0, value); let unit = 0;
    while (amount >= 1024 && unit < units.length - 1) { amount /= 1024; unit += 1; }
    return `${amount >= 10 || unit === 0 ? amount.toFixed(0) : amount.toFixed(1)} ${units[unit]}`;
  };
  const formatUptimeZh = (seconds) => {
    const total = Math.max(0, Math.floor(Number(seconds) || 0));
    const days = Math.floor(total / 86400);
    const hours = Math.floor((total % 86400) / 3600);
    const minutes = Math.floor((total % 3600) / 60);
    const parts = [];
    if (days) parts.push(`${days}天`);
    if (hours) parts.push(`${hours}小时`);
    if (minutes || !parts.length) parts.push(`${minutes}分钟`);
    return parts.join('');
  };

  // Normalize one /monitor/current sample (internal/monitoring.Sample JSON).
  const sampleView = (data = {}) => {
    const disks = Array.isArray(data.disk) ? data.disk : [];
    const networks = Array.isArray(data.network) ? data.network : [];
    const diskUsages = disks.map((item) => Number(item?.usage)).filter(Number.isFinite);
    return {
      cpuPercent: Number(data.cpu?.usage),
      memoryPercent: Number(data.memory?.usage),
      diskPercent: diskUsages.length ? Math.max(...diskUsages) : NaN,
      load1: Number(data.load?.one),
      uptimeSeconds: Number(data.uptimeSeconds),
      processCount: Number(data.processCount),
      rxRate: networks.reduce((sum, item) => sum + (Number(item?.receiveRateBytes) || 0), 0),
      txRate: networks.reduce((sum, item) => sum + (Number(item?.transmitRateBytes) || 0), 0),
      capturedAt: data.capturedAt,
    };
  };

  const clampPercent = (value) => (Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : 0);
  const gaugePercent = (type, view) => {
    if (type === 'cpu') return clampPercent(view.cpuPercent);
    if (type === 'memory') return clampPercent(view.memoryPercent);
    if (type === 'disk') return clampPercent(view.diskPercent);
    if (type === 'load') return clampPercent(Number(view.load1) * 25);
    if (type === 'processes') return clampPercent((Number(view.processCount) / 300) * 100);
    if (type === 'uptime') return ((Math.floor((Number(view.uptimeSeconds) || 0) / 60)) % 1440) / 14.4;
    return 0;
  };

  const renderGauges = (view) => {
    const grid = byId('monitorGrid');
    if (!grid) return;
    const alerts = [['CPU', view.cpuPercent], ['内存', view.memoryPercent], ['磁盘', view.diskPercent]].filter(([, value]) => Number.isFinite(value) && value >= 80);
    const summary = byId('monitorAlertSummary');
    if (summary) {
      summary.className = `monitor-alert-summary ${alerts.some(([, value]) => value >= 90) ? 'critical' : alerts.length ? 'warning' : 'healthy'}`;
      summary.textContent = alerts.length
        ? `${alerts.map(([label, value]) => `${label} ${value.toFixed(1)}%`).join('，')}，请优先检查峰值和相关进程。`
        : '资源指标处于正常阈值内；可通过趋势图定位短时波动。';
    }
    const cards = [
      ['CPU 使用率', view.cpuPercent, '%', 'cpu'],
      ['内存使用率', view.memoryPercent, '%', 'memory'],
      ['磁盘使用率', view.diskPercent, '%', 'disk'],
      ['系统负载', view.load1, '', 'load'],
      ['运行时间', view.uptimeSeconds, '', 'uptime'],
      ['进程数', view.processCount, '', 'processes'],
    ];
    grid.innerHTML = cards.map(([label, value, unit, type]) => {
      const offset = CIRCUMFERENCE * (1 - gaugePercent(type, view) / 100);
      const badge = type === 'uptime' ? '累计' : type === 'processes' ? '数量' : '实时';
      const displayValue = type === 'uptime' ? formatUptimeZh(value)
        : type === 'load' ? (Number.isFinite(Number(value)) ? Number(value).toFixed(2) : '-')
        : type === 'processes' ? (Number.isFinite(Number(value)) ? String(Math.round(Number(value))) : '-')
        : Number.isFinite(Number(value)) ? `${Number(value).toFixed(1)}${unit}` : '-';
      return `<div class="monitor-card monitor-card-gauge ${type}"><div class="monitor-card-gauge-head"><span>${escapeHtml(label)}</span><b class="metric-trend ${type === 'load' || type === 'processes' ? 'flat' : ''}" data-trend="${type}">${badge}</b></div><div class="metric-gauge"><svg viewBox="0 0 80 80" aria-hidden="true"><circle class="metric-gauge-track" cx="40" cy="40" r="34"></circle><circle class="metric-gauge-value" cx="40" cy="40" r="34" stroke-dasharray="${CIRCUMFERENCE.toFixed(2)}" stroke-dashoffset="${offset.toFixed(2)}"></circle></svg><strong>${escapeHtml(displayValue)}</strong></div></div>`;
    }).join('');
  };

  const updateTrends = (view, previous) => {
    if (!previous) return;
    [['cpu', view.cpuPercent, previous.cpu], ['memory', view.memoryPercent, previous.memory], ['disk', view.diskPercent, previous.disk]].forEach(([key, current, before]) => {
      const trend = root.querySelector(`[data-trend="${key}"]`);
      if (!trend || !Number.isFinite(current) || !Number.isFinite(before)) return;
      const delta = current - before;
      trend.className = `metric-trend ${delta > 0.1 ? 'up' : delta < -0.1 ? 'down' : 'flat'}`;
      trend.textContent = delta > 0.1 ? '▲ 上升' : delta < -0.1 ? '▼ 下降' : '— 稳定';
    });
  };

  const appendSample = (view) => {
    const sample = {
      time: view.capturedAt || new Date().toISOString(),
      cpu: view.cpuPercent, memory: view.memoryPercent, disk: view.diskPercent,
      networkRxRate: view.rxRate, networkTxRate: view.txRate,
    };
    state.samples.push(sample);
    if (state.samples.length > 30) state.samples.splice(0, state.samples.length - 30);
    return sample;
  };

  const renderSummary = (summaryData = {}) => {
    const grid = byId('monitorSummaryGrid');
    if (!grid) return;
    const metrics = [
      ['CPU', summaryData.cpu, (value) => `${value.toFixed(1)}%`],
      ['内存', summaryData.memory, (value) => `${value.toFixed(1)}%`],
      ['入站', summaryData.networkRx, formatNetworkRate],
      ['出站', summaryData.networkTx, formatNetworkRate],
    ];
    grid.hidden = !metrics.some(([, metric]) => Number.isFinite(metric?.current));
    if (grid.hidden) return;
    grid.innerHTML = metrics.map(([label, metric, format]) => `<div class="monitor-summary-item"><span>${escapeHtml(label)}</span><strong>${escapeHtml(Number.isFinite(metric?.current) ? format(metric.current) : '-')}</strong><small>均值 ${escapeHtml(Number.isFinite(metric?.avg) ? format(metric.avg) : '-')} · 峰值 ${escapeHtml(Number.isFinite(metric?.max) ? format(metric.max) : '-')}</small></div>`).join('');
  };

  const summaryFromRealtime = () => {
    const build = (key) => {
      const values = state.samples.map((sample) => sample[key]).filter(Number.isFinite);
      if (!values.length) return { current: NaN, avg: NaN, max: NaN };
      return { current: values[values.length - 1], avg: values.reduce((a, b) => a + b, 0) / values.length, max: Math.max(...values) };
    };
    return { cpu: build('cpu'), memory: build('memory'), networkRx: build('networkRxRate'), networkTx: build('networkTxRate') };
  };

  const summaryFromHistory = (points) => {
    const build = (avgKey, maxKey) => {
      const avgs = points.map((point) => Number(point?.[avgKey]?.avg)).filter(Number.isFinite);
      const maxes = points.map((point) => Number(point?.[maxKey]?.max)).filter(Number.isFinite);
      if (!avgs.length) return { current: NaN, avg: NaN, max: NaN };
      return { current: avgs[avgs.length - 1], avg: avgs.reduce((a, b) => a + b, 0) / avgs.length, max: maxes.length ? Math.max(...maxes) : Math.max(...avgs) };
    };
    return { cpu: build('cpu', 'cpu'), memory: build('memory', 'memory'), networkRx: build('networkReceive', 'networkReceive'), networkTx: build('networkTransmit', 'networkTransmit') };
  };

  const setHistoryState = (message = '', type = '') => {
    const node = byId('monitorHistoryState');
    if (!node) return;
    node.hidden = !message;
    node.className = `monitor-history-state ${type}`.trim();
    node.textContent = message;
  };

  // Trend charts: port of renderMonitorChart/bindMonitorChartTooltip from the
  // formal js/monitor.js. Series colors come from the shared chart-* classes.
  const CHARTS = [
    { id: 'monitorTrendCpu', status: 'monitorTrendCpuStatus', series: [{ key: 'cpu', className: 'cpu', label: 'CPU' }], max: 100, axis: (value) => `${value}%` },
    { id: 'monitorTrendMemory', status: 'monitorTrendMemoryStatus', series: [{ key: 'memory', className: 'memory', label: '内存' }], max: 100, axis: (value) => `${value}%` },
    { id: 'monitorTrendDisk', status: 'monitorTrendDiskStatus', series: [{ key: 'disk', className: 'disk', label: '磁盘' }], max: 100, axis: (value) => `${value}%` },
    { id: 'monitorTrendNetwork', status: 'monitorTrendNetworkStatus', series: [{ key: 'networkRxRate', className: 'network-rx', label: '入站' }, { key: 'networkTxRate', className: 'network-tx', label: '出站' }], axis: formatNetworkRate },
  ];
  const WIDTH = 720; const HEIGHT = 205; const LEFT = 48; const RIGHT = 12; const TOP = 14; const BOTTOM = 28;
  const PLOT_WIDTH = WIDTH - LEFT - RIGHT; const PLOT_HEIGHT = HEIGHT - TOP - BOTTOM;
  const exponentialEase = (t, delta) => {
    const strength = 3.2;
    if (Math.abs(delta) < 0.001) return t;
    if (delta > 0) return (Math.exp(strength * t) - 1) / (Math.exp(strength) - 1);
    return 1 - ((Math.exp(strength * (1 - t)) - 1) / (Math.exp(strength) - 1));
  };
  const niceMax = (value) => {
    if (!Number.isFinite(value) || value <= 0) return 1;
    const magnitude = 10 ** Math.floor(Math.log10(value));
    const normalized = value / magnitude;
    const step = normalized <= 1 ? 1 : normalized <= 2 ? 2 : normalized <= 5 ? 5 : 10;
    return step * magnitude;
  };
  const exponentialPath = (samples, key, y, yMax) => {
    const points = samples.map((sample, index) => ({ sample, index })).filter((point) => Number.isFinite(point.sample[key]));
    const x = (index) => LEFT + (samples.length <= 1 ? PLOT_WIDTH / 2 : (index / (samples.length - 1)) * PLOT_WIDTH);
    if (!points.length) return '';
    const clamp = (value) => Math.max(0, Math.min(yMax, value));
    if (points.length === 1) { return `M ${x(points[0].index).toFixed(1)} ${y(clamp(points[0].sample[key])).toFixed(1)}`; }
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

  const renderCharts = (samples = []) => {
    CHARTS.forEach((chart) => {
      const svg = byId(chart.id);
      if (!svg) return;
      const valid = samples.filter((sample) => chart.series.some((series) => Number.isFinite(sample[series.key])));
      const values = chart.series.flatMap((series) => samples.map((sample) => sample[series.key])).filter(Number.isFinite);
      const yMax = chart.max || niceMax(Math.max(...values, 0));
      const y = (value) => TOP + (1 - Math.max(0, Math.min(yMax, Number.isFinite(value) ? value : 0)) / yMax) * PLOT_HEIGHT;
      const gridValues = chart.max ? [0, 25, 50, 75, 100] : [0, yMax * .25, yMax * .5, yMax * .75, yMax];
      const grid = gridValues.map((value) => `<line class="chart-grid-line" x1="${LEFT}" y1="${y(value).toFixed(1)}" x2="${WIDTH - RIGHT}" y2="${y(value).toFixed(1)}"></line><text class="chart-axis-label" x="4" y="${(y(value) + 4).toFixed(1)}">${escapeHtml(chart.axis(value))}</text>`).join('');
      const paths = chart.series.map((series) => `<path class="chart-line ${series.className}" d="${exponentialPath(samples, series.key, y, yMax)}"></path>`).join('');
      const hoverDots = chart.series.map((series) => `<circle class="chart-hover-dot ${series.className}" data-hover-series="${series.key}" cx="0" cy="0" r="4" hidden></circle>`).join('');
      svg.innerHTML = `${grid}${paths}<g class="chart-hover-layer" hidden><line class="chart-crosshair" x1="0" y1="${TOP}" x2="0" y2="${HEIGHT - BOTTOM}"></line>${hoverDots}</g><rect class="monitor-chart-hitarea" x="${LEFT}" y="${TOP}" width="${PLOT_WIDTH}" height="${PLOT_HEIGHT}" tabindex="0" role="application" aria-label="移动鼠标查看采样详情"></rect>`;
      svg.__monitorChartModel = { samples, chart, width: WIDTH, height: HEIGHT, left: LEFT, top: TOP, plotWidth: PLOT_WIDTH, plotHeight: PLOT_HEIGHT, y };
      bindChartTooltip(svg);
      const statusNode = byId(chart.status);
      if (statusNode) statusNode.textContent = valid.length ? `${valid.length} 个采样点 · 最近 ${new Date(valid[valid.length - 1].time).toLocaleTimeString()}` : '等待采样';
    });
  };

  const bindChartTooltip = (svg) => {
    if (svg.__monitorTooltipBound) return;
    svg.__monitorTooltipBound = true;
    let pendingEvent = null;
    let frame = 0;
    const requestFrame = (callback) => typeof window.requestAnimationFrame === 'function' ? window.requestAnimationFrame(callback) : setTimeout(callback, 0);
    const cancelFrame = (handle) => {
      if (!handle) return;
      if (typeof window.cancelAnimationFrame === 'function') window.cancelAnimationFrame(handle);
      else clearTimeout(handle);
    };
    const hide = () => {
      pendingEvent = null;
      cancelFrame(frame);
      frame = 0;
      const tooltip = byId(`${svg.id}Tooltip`);
      const layer = svg.querySelector('.chart-hover-layer');
      if (tooltip) tooltip.hidden = true;
      if (layer) layer.hidden = true;
    };
    const render = (event) => {
      const model = svg.__monitorChartModel;
      if (!model?.samples.length) return hide();
      const geometry = svg.__monitorChartGeometry || (() => {
        const rect = svg.getBoundingClientRect();
        const card = svg.closest('.monitor-trend-card');
        const cardRect = card ? card.getBoundingClientRect() : null;
        const tooltip = byId(`${svg.id}Tooltip`);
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
        model.chart.series.forEach((series) => {
          const dot = layer.querySelector(`[data-hover-series="${series.key}"]`);
          const value = Number(sample[series.key]);
          if (!dot) return;
          if (!Number.isFinite(value)) { dot.hidden = true; return; }
          dot.hidden = false; dot.setAttribute('cx', x.toFixed(1)); dot.setAttribute('cy', model.y(value).toFixed(1));
        });
      }
      const tooltip = byId(`${svg.id}Tooltip`);
      if (!tooltip) return;
      const time = new Date(sample.time).toLocaleTimeString();
      const formatValue = (series, value) => Number.isFinite(value) ? (series.key.includes('Rate') ? formatNetworkRate(value) : `${value.toFixed(1)}%`) : '--';
      tooltip.textContent = `${time}\n${model.chart.series.map((series) => `${series.label} ${formatValue(series, Number(sample[series.key]))}`).join('  ')}`;
      tooltip.hidden = false;
      const { cardRect } = geometry;
      if (!cardRect) return;
      const xInCard = (x / model.width) * rect.width + (rect.left - cardRect.left);
      const tooltipWidth = geometry.tooltipWidth;
      tooltip.style.left = `${Math.max(8, Math.min(cardRect.width - tooltipWidth - 8, xInCard - tooltipWidth / 2))}px`;
      tooltip.style.top = `${Math.max(8, rect.top - cardRect.top + 8)}px`;
    };
    const schedule = (event) => {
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
    svg.addEventListener('pointerleave', (event) => { if (event.pointerType === 'mouse') hide(); });
    svg.addEventListener('blur', hide);
    window.addEventListener('resize', () => { delete svg.__monitorChartGeometry; });
  };

  const loadCurrent = async () => {
    if (!hostId || state.loading) return;
    state.loading = true;
    try {
      const response = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/monitor/current`, { credentials: 'same-origin' });
      const body = await response.json();
      if (!response.ok || !body.success) throw new Error(body.message || 'current failed');
      const view = sampleView(body.sample || {});
      const previous = state.samples[state.samples.length - 1];
      renderGauges(view);
      updateTrends(view, previous);
      appendSample(view);
      renderSummary(summaryFromRealtime());
      state.lastUpdated = new Date(view.capturedAt || Date.now()).toLocaleTimeString();
      state.countdown = REFRESH_SECONDS;
      setStatus(`更新于 ${state.lastUpdated} · ${REFRESH_SECONDS} 秒后自动刷新`);
    } catch {
      setStatus('实时更新失败');
    } finally {
      state.loading = false;
    }
  };

  const loadHistory = async () => {
    if (!hostId) return;
    setStatus('正在加载历史');
    setHistoryState('正在加载历史监控数据…');
    try {
      const range = state.range === 'realtime' ? '1h' : state.range;
      const response = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/monitor/history?range=${encodeURIComponent(range)}`, { credentials: 'same-origin' });
      const body = await response.json();
      if (!response.ok || !body.success) throw new Error(body.message || 'history failed');
      const points = Array.isArray(body.points) ? body.points : [];
      const samples = points.map((point) => ({
        time: point?.capturedAt,
        cpu: Number(point?.cpu?.avg),
        memory: Number(point?.memory?.avg),
        disk: Number(point?.diskUsage?.avg),
        networkRxRate: Number(point?.networkReceive?.avg),
        networkTxRate: Number(point?.networkTransmit?.avg),
      }));
      renderCharts(samples);
      renderSummary(summaryFromHistory(points));
      setHistoryState(samples.length ? `${body.range || range} 共 ${samples.length} 个聚合点，数据由服务端历史库提供。` : '暂无历史监控数据，后台采样完成后将在此显示。');
      setStatus('历史已加载');
    } catch (error) {
      renderCharts([]);
      renderSummary({});
      setHistoryState(error.message || '历史监控数据加载失败', 'error');
      setStatus('历史加载失败');
    }
  };

  const stopPolling = () => {
    if (state.timer) window.clearInterval(state.timer);
    if (state.countdownTimer) window.clearInterval(state.countdownTimer);
    state.timer = null;
    state.countdownTimer = null;
  };

  const startPolling = () => {
    stopPolling();
    state.countdown = REFRESH_SECONDS;
    loadCurrent();
    state.timer = window.setInterval(loadCurrent, REFRESH_SECONDS * 1000);
    state.countdownTimer = window.setInterval(() => {
      if (state.view !== 'realtime' || state.loading || !state.lastUpdated) return;
      if (state.countdown > 0) state.countdown -= 1;
      setStatus(`更新于 ${state.lastUpdated} · ${state.countdown} 秒后自动刷新`);
    }, 1000);
  };

  const syncRangeButtons = () => root.querySelectorAll('.monitor-range').forEach((button) => button.classList.toggle('active', button.dataset.monitorRange === state.range));
  const syncWorkspaceBlocks = () => {
    const realtimeBlock = root.querySelector('[data-monitor-realtime]');
    const historyBlock = root.querySelector('[data-monitor-history]');
    if (realtimeBlock) realtimeBlock.hidden = state.view !== 'realtime';
    if (historyBlock) historyBlock.hidden = state.view !== 'history';
  };

  const activateView = (view) => {
    if (view === 'alerts') { window.location.href = '/alerts'; return; }
    state.view = view === 'history' ? 'history' : 'realtime';
    root.querySelectorAll('.monitor-workspace-tabs [data-monitor-view]').forEach((button) => button.classList.toggle('active', button.dataset.monitorView === state.view));
    syncWorkspaceBlocks();
    if (state.view === 'history') {
      stopPolling();
      if (state.range === 'realtime') state.range = '1h';
      syncRangeButtons();
      loadHistory();
      return;
    }
    stopPolling();
    state.range = 'realtime';
    syncRangeButtons();
    setHistoryState('');
    startPolling();
  };

  const handleRangeClick = (range) => {
    if (!range) return;
    if (range === 'realtime') { activateView('realtime'); return; }
    state.range = range;
    if (state.view !== 'history') activateView('history');
    else { syncRangeButtons(); loadHistory(); }
  };

  root.querySelectorAll('.monitor-workspace-tabs [data-monitor-view]').forEach((button) => button.addEventListener('click', () => activateView(button.dataset.monitorView)));
  root.querySelectorAll('.monitor-range').forEach((button) => button.addEventListener('click', () => handleRangeClick(button.dataset.monitorRange)));
  byId('btnRefreshMonitor')?.addEventListener('click', () => {
    if (!hostId) return;
    if (state.view === 'history') loadHistory();
    else startPolling();
  });
  const hostSelect = byId('monitorHostSelect');
  if (hostSelect) hostSelect.addEventListener('change', (event) => {
    const value = event.target.value;
    window.location.href = value ? `/monitor?host=${encodeURIComponent(value)}` : '/monitor';
  });

  if (hostId) {
    startPolling();
  } else {
    setStatus('请先选择一台服务器');
  }
})();
