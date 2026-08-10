/** 服务器实时监控面板：多主机轮询与 SVG 趋势图。 */
let monitorTimer = null;
let monitorCountdownTimer = null;

function stopMonitorPolling() {
  if (monitorTimer) clearInterval(monitorTimer);
  if (monitorCountdownTimer) clearInterval(monitorCountdownTimer);
  monitorTimer = null;
  monitorCountdownTimer = null;
}
let monitorLoading = false;

const MonitorState = {
  selectedHostId: '',
  config: null,
  history: new Map(),
  generation: 0,
  setConfig(id, config) { this.selectedHostId = id || ''; this.config = config || null; populateMonitorHosts(); },
  async currentConfig() {
    if (this.selectedHostId) this.config = await HostStore.config(this.selectedHostId);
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

function resetMonitorUserState() {
  MonitorState.generation += 1;
  MonitorState.selectedHostId = '';
  MonitorState.config = null;
  MonitorState.history.clear();
  monitorLoading = false;
  stopMonitorPolling();
  const grid = $('#monitorGrid');
  if (grid) grid.textContent = '';
  const status = $('#monitorStatus');
  if (status) status.textContent = '请先登录';
  renderMonitorChart([]);
  populateMonitorHosts();
}

function renderMonitorLoading() { $('#monitorGrid').innerHTML = Array.from({ length: 6 }, () => '<div class="monitor-card"><div class="skeleton skeleton-line"></div><div class="skeleton skeleton-line monitor-skeleton-value"></div></div>').join(''); }

function populateMonitorHosts() {
  const select = $('#monitorHostSelect');
  if (!select) return;
  const current = MonitorState.selectedHostId;
  select.innerHTML = '<option value="">当前连接</option>' + HostStore.list().map(host => `<option value="${escapeHtml(host.id)}">${escapeHtml(host.name)}</option>`).join('');
  select.value = current;
}

function appendMonitorSample(data) {
  const samples = MonitorState.samples();
  const previous = samples[samples.length - 1];
  const numericOrNull = value => { const number = Number(value); return Number.isFinite(number) ? number : null; };
  samples.push({ time: data.sampledAt || new Date().toISOString(), cpu: numericOrNull(data.cpuPercent), memory: numericOrNull(data.memoryPercent), disk: numericOrNull(data.diskPercent) });
  if (samples.length > 30) samples.splice(0, samples.length - 30);
  if (previous) ['cpu', 'memory', 'disk'].forEach(key => {
    const trend = document.querySelector(`[data-trend="${key}"]`);
    if (!trend || !Number.isFinite(samples.at(-1)[key]) || !Number.isFinite(previous[key])) return;
    const delta = samples.at(-1)[key] - previous[key];
    trend.className = `metric-trend ${delta > 0.1 ? 'up' : delta < -0.1 ? 'down' : 'flat'}`;
    trend.textContent = delta > 0.1 ? '▲ 上升' : delta < -0.1 ? '▼ 下降' : '— 稳定';
  });
  renderMonitorChart(samples);
}

function renderMonitorChart(samples = []) {
  const svg = $('#monitorChart');
  if (!svg) return;
  const width = 720; const height = 230; const left = 38; const right = 12; const top = 18; const bottom = 28;
  const plotWidth = width - left - right; const plotHeight = height - top - bottom;
  const valid = samples.filter(sample => [sample.cpu, sample.memory, sample.disk].some(Number.isFinite));
  const y = value => top + (1 - Math.max(0, Math.min(100, Number.isFinite(value) ? value : 0)) / 100) * plotHeight;
  const exponentialEase = (t, delta) => {
    const strength = 3.2;
    if (Math.abs(delta) < 0.001) return t;
    if (delta > 0) return (Math.exp(strength * t) - 1) / (Math.exp(strength) - 1);
    return 1 - ((Math.exp(strength * (1 - t)) - 1) / (Math.exp(strength) - 1));
  };
  const exponentialPath = key => {
    const points = samples.filter(sample => Number.isFinite(sample[key]));
    const x = index => left + (points.length <= 1 ? plotWidth / 2 : (index / (points.length - 1)) * plotWidth);
    if (!points.length) return '';
    if (points.length === 1) { const px = x(0).toFixed(1); const py = y(points[0][key]).toFixed(1); return `M ${px} ${py}`; }
    let path = `M ${x(0).toFixed(1)} ${y(points[0][key]).toFixed(1)}`;
    for (let index = 0; index < points.length - 1; index += 1) {
      const start = points[index][key]; const end = points[index + 1][key];
      const startY = y(start); const endY = y(end); const delta = end - start;
      const y1 = startY + (endY - startY) * exponentialEase(1 / 3, delta);
      const y2 = startY + (endY - startY) * exponentialEase(2 / 3, delta);
      const x0 = x(index); const x3 = x(index + 1); const dx = (x3 - x0) / 3;
      path += ` C ${(x0 + dx).toFixed(1)} ${y1.toFixed(1)}, ${(x3 - dx).toFixed(1)} ${y2.toFixed(1)}, ${x3.toFixed(1)} ${endY.toFixed(1)}`;
    }
    return path;
  };
  const grid = [0, 25, 50, 75, 100].map(value => `<line class="chart-grid-line" x1="${left}" y1="${y(value)}" x2="${width - right}" y2="${y(value)}"></line><text class="chart-axis-label" x="4" y="${y(value) + 4}">${value}%</text>`).join('');
  svg.innerHTML = `${grid}<path class="chart-line cpu" d="${exponentialPath('cpu')}"></path><path class="chart-line memory" d="${exponentialPath('memory')}"></path><path class="chart-line disk" d="${exponentialPath('disk')}"></path>`;
  $('#monitorChartStatus').textContent = valid.length ? `${valid.length} 个采样点 · 最近 ${new Date(valid[valid.length - 1].time).toLocaleTimeString()}` : '等待采样';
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
  const generation = MonitorState.generation;
  monitorLoading = true; renderMonitorLoading(); $('#monitorStatus').textContent = '正在更新…';
  try {
    const cfg = await MonitorState.currentConfig();
    if (generation !== MonitorState.generation || !AppState.isAuthenticated) return;
    if (!cfg?.host || !cfg?.username) throw new Error('请先测试连接或选择一个主机');
    if (!cfg.password && !cfg.privateKey) throw new Error('SSH 凭据未验证，请先测试连接或从主机列表打开');
    const data = await http.post('/api/server-stats', cfg);
    if (generation !== MonitorState.generation || !AppState.isAuthenticated) return;
    renderMonitorCards(data); appendMonitorSample(data);
    $('#monitorStatus').textContent = `更新于 ${new Date(data.sampledAt || Date.now()).toLocaleTimeString()} · ${Math.round(APP_CONFIG.monitor.refreshInterval / 1000)} 秒后自动刷新`;
  } catch (error) { $('#monitorStatus').textContent = '更新失败'; showToast(error.message, 'error'); }
  finally { monitorLoading = false; }
}

function initMonitor() {
  $('#btnRefreshMonitor').addEventListener('click', loadMonitor);
  $('#monitorHostSelect').addEventListener('change', async event => { MonitorState.setConfig(event.target.value, null); if (event.target.value) { try { MonitorState.config = await HostStore.config(event.target.value); } catch (error) { showToast(error.message, 'error'); } } loadMonitor(); });
  populateMonitorHosts(); renderMonitorChart();
  EventBus.on('connection:changed', () => { if (!MonitorState.selectedHostId) { MonitorState.config = AppState.sshConfig; loadMonitor(); } populateMonitorHosts(); });
  EventBus.on('tab:changed', tab => { stopMonitorPolling(); if (tab === 'monitor') { let seconds = Math.round(APP_CONFIG.monitor.refreshInterval / 1000); loadMonitor(); monitorTimer = setInterval(() => { seconds = Math.round(APP_CONFIG.monitor.refreshInterval / 1000); loadMonitor(); }, APP_CONFIG.monitor.refreshInterval); monitorCountdownTimer = setInterval(() => { if (!monitorLoading && seconds > 0) { seconds--; $('#monitorStatus').textContent = `更新于 ${new Date().toLocaleTimeString()} · ${seconds} 秒后自动刷新`; } }, 1000); } });
}
