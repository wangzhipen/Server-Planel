// Thin Connect-page runtime. Host state, authorization, and secrets stay in Go.
(() => {
  const root = document.querySelector('[data-v4-connect]');
  if (!root) return;
  const $ = (selector) => root.querySelector(selector);
  const result = $('#connResult');
  let mode = 'direct';
  let selectedHostId = root.dataset.hostId || new URLSearchParams(location.search).get('host') || '';
  let polling;

  const request = async (url, options) => {
    const response = await fetch(url, { credentials: 'same-origin', ...options });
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
    if (!id) return;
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
    const hosts = body.hosts || [];
    let online = 0;
    for (const host of hosts) {
      try {
        if (host.connectionMode === 'agent') {
          const status = await request(`/api/v4/hosts/${encodeURIComponent(host.id)}/agent`);
          if (status.agent?.status === 'online') online += 1;
        } else {
          await request(`/api/v4/hosts/${encodeURIComponent(host.id)}/monitor/current`);
          online += 1;
        }
      } catch (_) { /* each host is independently reported below */ }
    }
    show(`已测试 ${hosts.length} 台主机，${online} 台可用。`, online === hosts.length ? 'success' : 'error');
  };
  document.querySelectorAll('[data-connection-mode]').forEach((button) => button.addEventListener('click', () => {
    mode = button.dataset.connectionMode === 'agent' ? 'agent' : 'direct';
    document.querySelectorAll('[data-connection-mode]').forEach((item) => item.classList.toggle('active', item === button));
    $('[data-direct-connection]')?.toggleAttribute('hidden', mode === 'agent');
    $('[data-agent-connection]')?.toggleAttribute('hidden', mode !== 'agent');
  }));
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
      mode = body.host?.connectionMode === 'agent' ? 'agent' : 'direct';
      document.querySelectorAll('[data-connection-mode]').forEach((item) => item.classList.toggle('active', item.dataset.connectionMode === mode));
      $('[data-direct-connection]')?.toggleAttribute('hidden', mode === 'agent');
      $('[data-agent-connection]')?.toggleAttribute('hidden', mode !== 'agent');
      if (mode === 'agent') $('#btnIssueAgentToken').hidden = false;
    } catch (_) { /* page authorization already guards the selected Host */ }
  };
  hydrateSelected().finally(startPolling);
})();
