(() => {
  const root = document.querySelector('[data-v5-inventory]');
  if (!root) return;
  const hostId = root.dataset.hostId;
  const list = root.querySelector('[data-inventory-list]');
  const status = root.querySelector('[data-inventory-status]');
  const monitoring = root.querySelector('[data-inventory-monitoring]');
  const values = { system: root.querySelector('[data-inventory-system]'), cpu: root.querySelector('[data-inventory-cpu]'), memory: root.querySelector('[data-inventory-memory]'), disk: root.querySelector('[data-inventory-disk]'), network: root.querySelector('[data-inventory-network]') };
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const summarize = (items) => {
    const by = (category, key) => items.find((item) => item.category === category && item.key === key)?.value || '';
    values.system.textContent = [by('system', 'distribution'), by('system', 'distribution_version'), by('system', 'kernel')].filter(Boolean).join(' / ') || '-';
    values.cpu.textContent = [by('cpu', 'model'), by('cpu', 'cores') ? `${by('cpu', 'cores')} cores` : ''].filter(Boolean).join(' · ') || '-';
    const used = Number(by('memory', 'used_bytes')); const total = Number(by('memory', 'total_bytes'));
    values.memory.textContent = total > 0 ? `${((used / total) * 100).toFixed(1)}%` : '-';
    const disks = items.filter((item) => item.category === 'disk'); values.disk.textContent = disks.length ? `${disks.length} mount(s)` : '-';
    values.network.textContent = `${items.filter((item) => item.category === 'network' && item.key.startsWith('interface:')).length} interface(s)`;
  };
  async function load(refresh = false) {
    status.textContent = '加载中';
    try {
      const response = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/inventory`, { method: refresh ? 'POST' : 'GET', credentials: 'same-origin', headers: { Accept: 'application/json', ...(refresh ? { 'Content-Type': 'application/json' } : {}) }, body: refresh ? '{}' : undefined });
      const body = await response.json();
      if (!response.ok || !body.success) throw new Error(body.message || 'inventory unavailable');
      const items = Array.isArray(body.items) ? body.items : [];
      summarize(items);
      list.innerHTML = items.length ? items.map((item) => `<tr><td>${escape(item.category)}</td><td>${escape(item.key)}</td><td><code>${escape(item.value)}</code></td><td>${escape(item.updatedAt || '-')}</td></tr>`).join('') : '<tr><td colspan="4" class="empty-hint">Agent 尚未上报 inventory</td></tr>';
      status.textContent = items.length ? 'Agent 已更新' : '等待 Agent';
      if (monitoring) {
        try {
          const monitorResponse = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/monitor/current`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
          const monitorBody = await monitorResponse.json();
          if (!monitorResponse.ok || !monitorBody.success) throw new Error(monitorBody.message || 'monitoring unavailable');
          const sample = monitorBody.sample || {};
          let historySummary = '';
          try {
            const historyResponse = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/monitor/history?range=1h`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
            const historyBody = await historyResponse.json();
            if (historyResponse.ok && historyBody.success) historySummary = ` · History ${Array.isArray(historyBody.points) ? historyBody.points.length : 0}`;
          } catch (_) { /* current metrics remain useful when history is unavailable */ }
          monitoring.textContent = `CPU ${Number(sample.cpu?.usage || 0).toFixed(1)}% · 内存 ${Number(sample.memory?.usage || 0).toFixed(1)}% · Load ${Number(sample.load?.one || 0).toFixed(2)}${historySummary}`;
        } catch (error) {
          monitoring.textContent = error.message || '监控暂不可用';
        }
      }
    } catch (error) {
      status.textContent = error.message || '加载失败';
      list.innerHTML = `<tr><td colspan="4" class="empty-hint">${escape(status.textContent)}</td></tr>`;
    }
  }
  root.querySelector('[data-inventory-refresh]')?.addEventListener('click', () => load(true));
  load();
})();
