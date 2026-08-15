(() => {
  const root = document.querySelector('[data-v4-monitor]');
  if (!root?.dataset.hostId) return;
  const status = document.querySelector('[data-monitor-status]');
  const range = document.querySelector('[data-monitor-range]');
  const current = document.querySelector('[data-monitor-current]');
  const history = document.querySelector('[data-monitor-history]');
  const setStatus = (text) => { if (status) status.textContent = text; };
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (character) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[character]);
  const metric = (selector, value, suffix = '') => { const node = document.querySelector(selector); if (node) node.textContent = `${Number(value || 0).toFixed(suffix === '%' ? 1 : 2)}${suffix}`; };
  const renderCurrent = (sample) => {
    metric('[data-current-cpu]', sample.cpu?.usage, '%'); metric('[data-current-memory]', sample.memory?.usage, '%'); metric('[data-current-load]', sample.load?.one); metric('[data-current-processes]', sample.processCount, ''); metric('[data-current-uptime]', sample.uptimeSeconds, 's');
    const disks = document.querySelector('[data-current-disks]');
    if (disks) disks.innerHTML = (sample.disk || []).map((disk) => `<tr><td>${escape(disk.filesystem)}</td><td>${escape(disk.mount)}</td><td>${Number(disk.usage || 0).toFixed(1)}%</td></tr>`).join('');
    const network = document.querySelector('[data-current-network]');
    if (network) network.innerHTML = (sample.network || []).map((item) => `<tr><td>${escape(item.interface)}</td><td>${Math.round(item.receiveRateBytes || 0)}</td><td>${Math.round(item.transmitRateBytes || 0)}</td></tr>`).join('');
    const processes = document.querySelector('[data-current-process-top]');
    if (processes) processes.innerHTML = (sample.processTop || []).map((item) => `<tr><td>${Number(item.pid || 0)}</td><td>${escape(item.user)}</td><td>${escape(item.name)}</td><td>${Number(item.cpu || 0).toFixed(1)}%</td><td>${Number(item.memory || 0).toFixed(1)}%</td></tr>`).join('');
  };
  const drawChart = (name, points, fields, colors) => {
    const chart = document.querySelector(`[data-history-chart="${name}"]`); if (!chart) return;
    const values = points.flatMap((point) => fields.map((field) => Number(point[field]?.avg || 0)));
    const maximum = Math.max(1, ...values);
    const line = (field) => points.map((point, index) => `${index ? 'L' : 'M'}${points.length < 2 ? 0 : index * 1000 / (points.length - 1)},${150 - Number(point[field]?.avg || 0) * 140 / maximum}`).join(' ');
    chart.innerHTML = points.length ? fields.map((field, index) => `<path d="${line(field)}" fill="none" stroke="${colors[index]}" stroke-width="4"/>`).join('') : '';
  };
  const drawHistory = (points) => {
    drawChart('cpu', points, ['cpu'], ['#635bdf']); drawChart('memory', points, ['memory'], ['#22763b']);
    drawChart('disk', points, ['diskUsage', 'diskIORead', 'diskIOWrite'], ['#635bdf', '#c98324', '#22763b']);
    drawChart('network', points, ['networkReceive', 'networkTransmit'], ['#22763b', '#635bdf']);
  };
  const loadHistory = async () => {
    setStatus('\u6b63\u5728\u52a0\u8f7d\u5386\u53f2');
    try {
      const response = await fetch(`/api/v4/hosts/${encodeURIComponent(root.dataset.hostId)}/monitor/history?range=${encodeURIComponent(range?.value || '1h')}`, { credentials: 'same-origin' });
      const body = await response.json();
      if (!response.ok || !body.success) throw new Error(body.message || 'history failed');
      drawHistory(body.points || []); setStatus('\u5386\u53f2\u5df2\u52a0\u8f7d');
    } catch { setStatus('\u5386\u53f2\u52a0\u8f7d\u5931\u8d25'); drawHistory([]); }
  };
  const refreshCurrent = async () => {
    try {
      const response = await fetch(`/api/v4/hosts/${encodeURIComponent(root.dataset.hostId)}/monitor/current`, { credentials: 'same-origin' });
      const body = await response.json(); if (!response.ok || !body.success) throw new Error(body.message || 'current failed');
      renderCurrent(body.sample); setStatus('\u5b9e\u65f6\u5df2\u66f4\u65b0');
    } catch { setStatus('\u5b9e\u65f6\u66f4\u65b0\u5931\u8d25'); }
  };
  document.querySelectorAll('[data-monitor-view]').forEach((button) => button.addEventListener('click', () => {
    const historyMode = button.dataset.monitorView === 'history';
    document.querySelectorAll('[data-monitor-view]').forEach((item) => item.classList.toggle('active', item === button));
    current?.classList.toggle('hidden', historyMode); history?.classList.toggle('visible', historyMode);
    if (historyMode) loadHistory();
  }));
  range?.addEventListener('change', loadHistory);
  window.setInterval(() => { if (!history?.classList.contains('visible')) refreshCurrent(); }, 10000);
})();
