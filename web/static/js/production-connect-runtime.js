// Thin Connect-page runtime. Host state, authorization, and secrets stay in Go.
// Visual markup mirrors the legacy js/hosts.js renderHostList output.
(() => {
  const root = document.querySelector('[data-v4-connect]');
  if (!root) return;
  const $ = (selector) => root.querySelector(selector);
  const result = $('#connResult');
  let mode = 'direct';
  let selectedHostId = root.dataset.hostId || new URLSearchParams(location.search).get('host') || '';
  let polling;

  const request = async (url, options) => {
    const response = await serverPanelApi.fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || '请求失败');
    return body;
  };
  const show = (message, tone = '') => {
    if (!result) return;
    result.hidden = false;
    result.className = `conn-result ${tone}`.trim();
    result.textContent = message;
  };
  const slug = (value) => {
    const normalized = String(value || '').trim().toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^-+|-+$/g, '');
    return (normalized || `host-${Date.now()}`).slice(0, 120);
  };
  const fields = () => ({
    address: $('#sshHost')?.value.trim() || '',
    sshPort: Number($('#sshPort')?.value || 22),
    rdpPort: Number($('#sshDesktopPort')?.value || 3389),
    username: $('#sshUser')?.value.trim() || '',
    name: $('#sshHostName')?.value.trim() || '',
    os: $('#sshPlatform')?.value || 'linux',
    environment: $('#sshEnvironment')?.value || 'physical',
    monitorType: $('#sshMonitorBackend')?.value || 'auto',
    password: $('#sshPass')?.value || '',
    privateKey: $('#sshPrivateKey')?.value || ''
  });
  const hostID = () => selectedHostId || slug(fields().name || fields().address);
  const setAgentText = (selector, value) => { const node = $(selector); if (node) node.textContent = value || '--'; };

  const HINTS = {
    direct: 'Linux 主机测试验证 SSH；Windows 主机在远程桌面启用时验证 RDP。VMware/云虚拟机使用客体 IP 或 DNS 连接；远程 SFTP 与 WebShell 仅用于已验证 SSH 管理通道。',
    agent: 'Agent 由目标服务器主动通过 HTTPS 连接面板，适用于异地、NAT、内网及无公网 IP 的服务器。保存主机后复制安装命令到目标主机执行即可。'
  };
  const applyMode = (next) => {
    mode = next === 'agent' ? 'agent' : 'direct';
    document.querySelectorAll('[data-connection-mode]').forEach((item) => item.classList.toggle('active', item.dataset.connectionMode === mode));
    root.querySelectorAll('.direct-connection-field').forEach((field) => field.toggleAttribute('hidden', mode === 'agent'));
    $('#sshDesktopPortField')?.toggleAttribute('hidden', mode === 'agent' || $('#sshPlatform')?.value !== 'windows');
    $('#agentConnectionInfo')?.toggleAttribute('hidden', mode !== 'agent');
    $('#btnUnlockSSH')?.toggleAttribute('hidden', mode === 'agent');
    const hint = $('#connectionModeHint');
    if (hint) hint.textContent = HINTS[mode];
    const testLabel = $('#btnTestConn span:last-child');
    const saveLabel = $('#btnSaveConn span:last-child');
    if (testLabel) testLabel.textContent = mode === 'agent' ? '检查 Agent 状态' : '测试连接';
    if (saveLabel) saveLabel.textContent = mode === 'agent' ? '保存并生成接入命令' : '保存到主机列表';
    if (mode === 'agent') {
      if ($('#sshUser') && !$('#sshUser').value) $('#sshUser').value = 'agent';
      $('#sshPass').value = '';
      $('#sshPrivateKey').value = '';
      if ($('#agentConnectionStatus')) $('#agentConnectionStatus').textContent = 'Agent 将从目标主机主动连接面板';
      if ($('#agentConnectionDetail')) $('#agentConnectionDetail').textContent = '保存后生成一次性注册令牌；Agent 在线后，监控会自动写入当前主机。';
    }
  };
  const syncDesktopPort = () => {
    $('#sshDesktopPortField')?.toggleAttribute('hidden', mode === 'agent' || $('#sshPlatform')?.value !== 'windows');
  };

  const renderAgent = (agent) => {
    if (!agent) return;
    const identity = agent.identity || {};
    setAgentText('#agentConnectionStatus', agent.status || 'offline');
    setAgentText('#agentIdValue', agent.agentId);
    setAgentText('#agentLastHeartbeat', agent.lastHeartbeat ? new Date(agent.lastHeartbeat).toLocaleString() : '--');
    setAgentText('#agentVersion', agent.version);
    setAgentText('#agentIdentity', [identity.hostname, ...(identity.ips || []).map((item) => item.address)].filter(Boolean).join(' / '));
    const metrics = agent.latestSample;
    setAgentText('#agentMetricsStatus', metrics ? '正常' : '等待采样');
    setAgentText('#agentMetricCpu', metrics?.cpu?.usage === undefined ? '等待采样' : `${Number(metrics.cpu.usage).toFixed(1)}%`);
    setAgentText('#agentMetricMemory', metrics?.memory?.usage === undefined ? '等待采样' : `${Number(metrics.memory.usage).toFixed(1)}%`);
    setAgentText('#agentMetricDisk', metrics?.disk?.[0]?.usage === undefined ? '等待采样' : `${Number(metrics.disk[0].usage).toFixed(1)}%`);
    setAgentText('#agentMetricNetwork', metrics?.network?.length ? `${metrics.network.length} 个接口` : '等待采样');
    setAgentText('#agentMetricUptime', metrics?.uptimeSeconds === undefined ? '等待采样' : `${Math.floor(Number(metrics.uptimeSeconds) / 3600)} 小时`);
  };
  const loadAgent = async (id = hostID()) => {
    if (!id) return null;
    try {
      const body = await request(`/api/v4/hosts/${encodeURIComponent(id)}/agent`);
      renderAgent(body.agent);
      if ($('#agentConnectionDetail')) $('#agentConnectionDetail').textContent = `Agent ${body.agent?.status || 'offline'} · capability 由 Agent 上报`;
      return body.agent;
    } catch (error) {
      setAgentText('#agentConnectionStatus', '等待注册');
      if ($('#agentConnectionDetail')) $('#agentConnectionDetail').textContent = error.message;
      return null;
    }
  };
  const startPolling = () => {
    clearInterval(polling);
    if (!selectedHostId) return;
    polling = setInterval(() => loadAgent(selectedHostId).catch(() => {}), 5000);
    loadAgent(selectedHostId).catch(() => {});
  };
  const issueToken = async () => {
    if (!selectedHostId) { show('请先保存 Agent 主机', 'error'); return; }
    const body = await request(`/api/v4/hosts/${encodeURIComponent(selectedHostId)}/agent/registration-token`, { method: 'POST' });
    const tokenBox = $('#agentRegistrationToken');
    if (tokenBox) { tokenBox.hidden = false; tokenBox.querySelector('code').textContent = body.registrationToken || ''; }
    const commandBox = $('#agentInstallCommandBox');
    if (commandBox && body.installCommand) { commandBox.hidden = false; $('#agentInstallCommand').textContent = body.installCommand; }
    $('#btnIssueAgentToken').hidden = false;
    show('一次性 Agent Token 已生成，请在目标主机执行安装命令。', 'success');
  };
  const save = async () => {
    const value = fields();
    if (!value.address && mode === 'direct') throw new Error('请填写主机地址');
    if (mode === 'direct' && !value.username) throw new Error('请填写用户名');
    const id = hostID();
    let credentialID = '';
    if (mode === 'direct') {
      if (!value.password && !value.privateKey) throw new Error('请填写密码或 SSH 私钥');
      const credential = await request('/api/v4/credentials', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ username: value.username, password: value.password, privateKey: value.privateKey }) });
      credentialID = credential.credential.ID;
    }
    const payload = { id, name: value.name || value.address || id, address: value.address || 'pending-agent', sshPort: value.sshPort, rdpPort: value.rdpPort, os: value.os, environment: value.environment, monitorType: value.monitorType, connectionMode: mode, credentialId: credentialID };
    const host = await request(selectedHostId ? `/api/v4/hosts/${encodeURIComponent(selectedHostId)}` : '/api/v4/hosts', { method: selectedHostId ? 'PATCH' : 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });
    selectedHostId = host.host.ID;
    $('#sshPass').value = ''; $('#sshPrivateKey').value = '';
    if (mode === 'agent') await issueToken();
    startPolling();
    await renderHostList();
    show(mode === 'agent' ? 'Agent 主机已保存，等待注册。' : '主机已保存，凭据已由服务端加密。', 'success');
    return host.host;
  };
  const test = async () => {
    const value = fields();
    if (!selectedHostId && mode === 'direct') {
      if (!value.address || !value.username || (!value.password && !value.privateKey)) throw new Error('请填写地址、用户名和密码或私钥');
      await request('/api/v4/hosts/test-connection', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ address: value.address, port: value.sshPort, username: value.username, password: value.password, privateKey: value.privateKey }) });
      show('Direct SSH 握手成功，可以保存主机。', 'success');
      return;
    }
    if (!selectedHostId) await save();
    if (!selectedHostId) return;
    if (mode === 'agent') {
      const agent = await loadAgent(selectedHostId);
      if (!agent || agent.status !== 'online') throw new Error(`Agent 当前不可用（${agent?.status || '未注册'}）`);
      show('Agent 在线，连接可用。', 'success');
      return;
    }
    const body = await request(`/api/v4/hosts/${encodeURIComponent(selectedHostId)}/monitor/current`);
    show(`连接成功，监控来源：${body.sample?.source || 'agent/direct'}`, 'success');
  };
  const testAll = async () => {
    const body = await request('/api/v4/hosts');
    // The hosts API emits capitalized keys (ID/ConnectionMode), so normalize before use.
    const hosts = (body.hosts || []).map(normalizeHost);
    let online = 0;
    for (const host of hosts) {
      const status = host.ID ? $(`[data-host-status="${CSS.escape(host.ID)}"]`) : null;
      if (status) { status.className = 'host-status testing'; status.textContent = '测试中...'; }
      try {
        if (host.connectionMode === 'agent') {
          const result = await request(`/api/v4/hosts/${encodeURIComponent(host.ID)}/agent`);
          if (result.agent?.status !== 'online') throw new Error('Agent 离线或未注册');
        } else {
          await request(`/api/v4/hosts/${encodeURIComponent(host.ID)}/monitor/current`);
        }
        online += 1;
        if (status) { status.className = 'host-status success'; status.textContent = `最近连接 ${new Date().toLocaleString()}`; }
      } catch (error) {
        if (status) { status.className = 'host-status error'; status.textContent = error.message || '测试失败'; }
      }
    }
    show(`已测试 ${hosts.length} 台主机，${online} 台可用。`, online === hosts.length ? 'success' : 'error');
  };

  const ENVIRONMENT_LABELS = { vmware: 'VMware VM', cloud: '云虚拟机' };
  const MONITOR_LABELS = { prometheus: 'Prometheus', agent: 'Agent 上报', ssh: 'SSH 采样', none: '未启用' };
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
  // The Go Host struct has no json tags, so the API emits capitalized keys;
  // tolerate both cases for forward compatibility.
  const normalizeHost = (h) => ({
    ID: h.ID ?? h.id ?? '',
    name: h.Name ?? h.name ?? '',
    address: h.Address ?? h.address ?? '',
    connectionMode: h.ConnectionMode ?? h.connectionMode ?? '',
    os: (h.OS ?? h.os ?? '').toLowerCase(),
    environment: h.Environment ?? h.environment ?? '',
    monitorType: h.MonitorType ?? h.monitorType ?? '',
    enabled: h.Enabled ?? h.enabled ?? true,
    sshPort: h.SSHPort ?? h.sshPort ?? 22,
    rdpPort: h.RDPPort ?? h.rdpPort ?? 3389,
  });
  const loadHostIntoForm = async (id) => {
    const body = globalThis.SERVER_PANEL_V8_API ? await globalThis.SERVER_PANEL_V8_API.getHost(id) : await request(`/api/v4/hosts/${encodeURIComponent(id)}`);
    const host = normalizeHost(body.host || {});
    if ($('#sshHost')) $('#sshHost').value = host.address || '';
    if ($('#sshPort')) $('#sshPort').value = host.sshPort || 22;
    if ($('#sshDesktopPort')) $('#sshDesktopPort').value = host.rdpPort || 3389;
    if ($('#sshUser')) $('#sshUser').value = '';
    if ($('#sshHostName')) $('#sshHostName').value = host.name || '';
    if ($('#sshPlatform')) $('#sshPlatform').value = host.os || 'linux';
    if ($('#sshEnvironment')) $('#sshEnvironment').value = host.environment || 'physical';
    if ($('#sshMonitorBackend')) $('#sshMonitorBackend').value = host.monitorType || 'auto';
    if ($('#sshPass')) $('#sshPass').value = '';
    if ($('#sshPrivateKey')) $('#sshPrivateKey').value = '';
    selectedHostId = host.ID || id;
    applyMode(host.connectionMode === 'agent' ? 'agent' : 'direct');
    syncDesktopPort();
    startPolling();
  };
  const renderHostList = async () => {
    const container = $('#hostList');
    if (!container) return;
    let hosts = [];
    try {
      const body = globalThis.SERVER_PANEL_V8_API ? await globalThis.SERVER_PANEL_V8_API.listHosts() : await request('/api/v4/hosts');
      hosts = body.hosts || [];
    } catch (_) {
      container.innerHTML = '<p class="host-list-empty">主机列表加载失败，请稍后重试或重新登录。</p>';
      return;
    }
    if (!hosts.length) {
      container.innerHTML = '<p class="host-list-empty">当前账号尚未分配服务器</p>';
      return;
    }
    container.innerHTML = hosts.map((raw) => {
      const host = normalizeHost(raw);
      const meta = `${host.connectionMode === 'agent' ? 'agent' : '--'}@${escape(host.address)}:${host.sshPort || 22} · ${host.os === 'windows' ? 'Windows' : 'Linux'} · ${ENVIRONMENT_LABELS[host.environment] || '普通主机'} · ${MONITOR_LABELS[host.monitorType] || '监控自动'}`;
      return `<article class="host-list-item" data-host-id="${escape(host.ID)}"><div class="host-list-main"><span class="host-list-icon" data-ui-icon="${host.connectionMode === 'agent' ? 'bolt' : 'server'}" aria-hidden="true"></span><div><strong>${escape(host.name || host.address)}</strong><small>${meta}</small></div></div><div class="host-list-meta"><span class="host-status" data-host-status="${escape(host.ID)}">${host.enabled === false ? '已停用' : '尚未测试'}</span><div class="host-list-actions"><button class="btn btn-secondary btn-sm icon-label" type="button" data-host-load="${escape(host.ID)}"><span data-ui-icon="home" aria-hidden="true"></span><span>载入</span></button><button class="btn btn-secondary btn-sm icon-label" type="button" data-host-test="${escape(host.ID)}"><span data-ui-icon="search" aria-hidden="true"></span><span>测试</span></button><button class="btn btn-secondary btn-sm icon-label" type="button" data-host-shell="${escape(host.ID)}"><span data-ui-icon="terminal" aria-hidden="true"></span><span>WebShell</span></button><button class="btn btn-secondary btn-sm icon-label" type="button" data-host-monitor="${escape(host.ID)}"><span data-ui-icon="chart" aria-hidden="true"></span><span>监控</span></button><button class="btn btn-secondary btn-sm icon-label" type="button" data-host-desktop="${escape(host.ID)}"><span data-ui-icon="server" aria-hidden="true"></span><span>远程桌面</span></button><button class="btn btn-secondary btn-sm icon-label file-action-danger" type="button" data-host-delete="${escape(host.ID)}" title="删除主机"><span data-ui-icon="trash" aria-hidden="true"></span><span>删除</span></button></div></div></article>`;
    }).join('');
    globalThis.hydrateUiIcons?.(container);
    const normalized = hosts.map(normalizeHost);
    normalized.filter((host) => host.connectionMode === 'agent').forEach(async (host) => {
      const row = container.querySelector(`[data-host-id="${CSS.escape(host.ID)}"]`);
      if (!row) return;
      const status = row.querySelector('[data-host-status]');
      try {
        const body = await request(`/api/v4/hosts/${encodeURIComponent(host.ID)}/agent`);
        const online = body.agent?.status === 'online';
        if (status) { status.className = `host-status ${online ? 'success' : 'error'}`; status.textContent = online ? `Agent 在线 · ${body.agent.lastHeartbeat ? new Date(body.agent.lastHeartbeat).toLocaleString() : '刚刚'}` : 'Agent 待注册或离线'; }
      } catch (_) { if (status) { status.className = 'host-status error'; status.textContent = 'Agent 待注册或离线'; } }
    });
    container.querySelectorAll('[data-host-test]').forEach((button) => button.addEventListener('click', async () => {
      const id = button.dataset.hostTest;
      const row = container.querySelector(`[data-host-id="${CSS.escape(id)}"] .host-status`);
      if (row) row.textContent = '测试中...';
      try {
        const detail = globalThis.SERVER_PANEL_V8_API ? await globalThis.SERVER_PANEL_V8_API.getHost(id) : await request(`/api/v4/hosts/${encodeURIComponent(id)}`);
        const detailHost = normalizeHost(detail.host || {});
        if (detailHost.connectionMode === 'agent') {
          const body = await request(`/api/v4/hosts/${encodeURIComponent(id)}/agent`);
          if (body.agent?.status !== 'online') throw new Error('Agent 离线');
        } else {
          await request(`/api/v4/hosts/${encodeURIComponent(id)}/monitor/current`);
        }
        if (row) { row.className = 'host-status success'; row.textContent = `最近连接 ${new Date().toLocaleString()}`; }
      } catch (error) {
        if (row) { row.className = 'host-status error'; row.textContent = error.message || '测试失败'; }
      }
    }));
    container.querySelectorAll('[data-host-load]').forEach((button) => button.addEventListener('click', () => { loadHostIntoForm(button.dataset.hostLoad).catch((error) => show(error.message, 'error')); }));
    container.querySelectorAll('[data-host-shell]').forEach((button) => button.addEventListener('click', () => { window.open(`/terminal?host=${encodeURIComponent(button.dataset.hostShell)}`, '_blank'); }));
    container.querySelectorAll('[data-host-monitor]').forEach((button) => button.addEventListener('click', () => { window.open(`/monitor?host=${encodeURIComponent(button.dataset.hostMonitor)}`, '_blank'); }));
    container.querySelectorAll('[data-host-desktop]').forEach((button) => button.addEventListener('click', () => { window.open(`/hosts/${encodeURIComponent(button.dataset.hostDesktop)}/remote-desktop`, '_blank'); }));
    container.querySelectorAll('[data-host-delete]').forEach((button) => button.addEventListener('click', async () => {
      const id = button.dataset.hostDelete;
      if (!window.confirm('确定删除该主机配置？此操作不可恢复。')) return;
      try {
        await request(`/api/v4/hosts/${encodeURIComponent(id)}`, { method: 'DELETE' });
        if (selectedHostId === id) selectedHostId = '';
        await renderHostList();
        show('主机已删除。', 'success');
      } catch (error) { show(error.message, 'error'); }
    }));
  };

  document.querySelectorAll('[data-connection-mode]').forEach((button) => button.addEventListener('click', () => applyMode(button.dataset.connectionMode)));
  $('#sshPlatform')?.addEventListener('change', syncDesktopPort);
  $('#btnSaveConn')?.addEventListener('click', async () => { try { await save(); } catch (error) { show(error.message, 'error'); } });
  $('#btnTestConn')?.addEventListener('click', async () => { try { await test(); } catch (error) { show(error.message, 'error'); } });
  $('#btnTestAllHosts')?.addEventListener('click', async () => { try { await testAll(); } catch (error) { show(error.message, 'error'); } });
  $('#btnUnlockSSH')?.addEventListener('click', () => show('凭据由 Go 服务端加密保存，浏览器不会解锁或持久化密码。', 'success'));
  $('#btnIssueAgentToken')?.addEventListener('click', () => issueToken().catch((error) => show(error.message, 'error')));
  const copy = (selector, label) => {
    const value = $(selector)?.textContent || '';
    if (!value || !navigator.clipboard) { show('浏览器不支持自动复制，请手动复制。', 'error'); return; }
    navigator.clipboard.writeText(value).then(() => show(`${label}已复制。`, 'success')).catch(() => show('浏览器不支持自动复制，请手动复制。', 'error'));
  };
  $('#btnCopyAgentToken')?.addEventListener('click', () => copy('#agentRegistrationToken code', 'Token'));
  $('#btnCopyAgentCommand')?.addEventListener('click', () => copy('#agentInstallCommand', '安装命令'));
  const hydrateSelected = async () => {
    if (!selectedHostId) return;
    try {
      const body = await request(`/api/v4/hosts/${encodeURIComponent(selectedHostId)}`);
      const host = normalizeHost(body.host || {});
      applyMode(host.connectionMode === 'agent' ? 'agent' : 'direct');
      syncDesktopPort();
      if (mode === 'agent' && $('#btnIssueAgentToken')) $('#btnIssueAgentToken').hidden = false;
    } catch (error) {
      show(`当前主机信息加载失败：${error.message}`, 'error');
    }
  };
  applyMode('direct');
  hydrateSelected().finally(() => { startPolling(); renderHostList().catch(() => {}); });
})();
