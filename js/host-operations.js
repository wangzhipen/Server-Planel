/** Host Operations UI: Host-ID-scoped overview, services, processes, and ports. */
const HostOperationsState = {
  hostId: '', generation: 0, activeTab: 'overview', services: [], processes: [], ports: [], busy: new Set(),
  page: { services: 1, processes: 1, ports: 1 }, pageSize: { services: 20, processes: 20, ports: 20 },
};

function hostOperationsHostId() { return HostOperationsState.hostId || AppState.activeHostId || ''; }
function hostOperationsUrl(path) { return `/api/hosts/${encodeURIComponent(hostOperationsHostId())}${path}`; }
function hostOperationsEscape(value) { return escapeHtml(value === null || value === undefined || value === '' ? '-' : String(value)); }
function hostOperationsStateText(message, type = '') { const target = $('#hostOperationsState'); if (!target) return; target.className = `host-operations-state ${type}`; target.textContent = message || ''; target.hidden = !message; }
function hostOperationsEmpty(target, cols, message) { $(target).innerHTML = `<tr><td colspan="${cols}" class="empty-hint">${hostOperationsEscape(message)}</td></tr>`; }
function hostOperationsStatus(value) { const target = $('#hostOperationsStatus'); if (target) target.textContent = value; }
function hostOperationsIconButton(icon, label, action, value, disabled = false, danger = false) { return `<button type="button" class="btn btn-secondary btn-sm host-operation-button ${danger ? 'host-operation-danger' : ''}" data-host-operation="${escapeHtml(action)}" data-host-operation-value="${escapeHtml(value)}" ${disabled ? 'disabled' : ''} title="${escapeHtml(label)}" aria-label="${escapeHtml(label)}">${uiIcon(icon)}</button>`; }
function hostOperationsBadge(value) { const normalized = String(value || '').toLowerCase(); const type = normalized === 'active' || normalized === 'running' ? 'good' : normalized === 'failed' ? 'bad' : normalized === 'activating' || normalized === 'reloading' ? 'pending' : 'idle'; return `<span class="host-operation-badge ${type}">${uiIcon(type === 'good' ? 'check' : type === 'bad' ? 'alert' : 'clock')}<span>${hostOperationsEscape(value || '未知')}</span></span>`; }
function hostOperationsBytes(value) { return Number.isFinite(Number(value)) ? formatSize(Number(value)) : '-'; }
function hostOperationsPercent(value) { return Number.isFinite(Number(value)) ? `${Number(value).toFixed(1)}%` : '-'; }
function hostOperationsTypeLabel(type) { return ({ services: 'Service', processes: 'Process', ports: 'Port' })[type]; }

function populateHostOperationsHosts() {
  const select = $('#hostOperationsHost'); if (!select) return;
  const existing = select.value || hostOperationsHostId(); const hosts = HostStore.list().filter(host => host.enabled !== false);
  select.innerHTML = '<option value="">选择主机</option>' + hosts.map(host => `<option value="${escapeHtml(host.id)}">${escapeHtml(host.name || host.host)} (${escapeHtml(host.host)})</option>`).join('');
  const selected = hosts.some(host => host.id === existing) ? existing : '';
  select.value = selected; HostOperationsState.hostId = selected;
}

function renderHostOperationsOverview(overview) {
  const target = $('#hostOperationsOverview'); if (!target) return;
  const metrics = [
    ['home', '主机名', overview.hostname], ['server', '系统', overview.os], ['activity', '内核', overview.kernel], ['settings', '架构', overview.architecture],
    ['activity', 'CPU', overview.cpu?.model], ['chart', '逻辑核心', overview.cpu?.cores], ['network', '可用内存', hostOperationsBytes(overview.memory?.availableBytes)], ['clock', '运行时间', overview.uptimeSeconds === null ? '-' : `${Math.floor(overview.uptimeSeconds / 86400)} 天 ${Math.floor((overview.uptimeSeconds % 86400) / 3600)} 小时`],
  ];
  target.innerHTML = metrics.map(([icon, label, value]) => `<div class="host-operation-metric"><span class="host-operation-metric-icon">${uiIcon(icon)}</span><div><small>${escapeHtml(label)}</small><strong title="${hostOperationsEscape(value)}">${hostOperationsEscape(value)}</strong></div></div>`).join('');
}

async function loadAgentHostOperationsOverview(host, generation) {
  const data = await http.get(`/api/hosts/${encodeURIComponent(host.id)}/agent/status`);
  if (generation !== HostOperationsState.generation || host.id !== hostOperationsHostId()) return;
  const identity = data.agent?.identity || {};
  const metrics = data.metrics || {};
  renderHostOperationsOverview({
    hostname: identity.hostname || host.name || host.host,
    os: identity.os || (host.platform === 'windows' ? 'Windows' : 'Linux / Unix'),
    kernel: data.agent?.connectionStatus === 'online' ? 'Agent 在线采集' : 'Agent 离线',
    architecture: identity.architecture || '-',
    cpu: { model: Number.isFinite(Number(metrics.cpuPercent)) ? `使用率 ${Number(metrics.cpuPercent).toFixed(1)}%` : '等待采样', cores: null },
    memory: { availableBytes: Number.isFinite(Number(metrics.memoryTotalBytes)) && Number.isFinite(Number(metrics.memoryUsedBytes)) ? Number(metrics.memoryTotalBytes) - Number(metrics.memoryUsedBytes) : null },
    uptimeSeconds: Number.isFinite(Number(metrics.uptimeSeconds)) ? Number(metrics.uptimeSeconds) : null,
  });
  hostOperationsStatus(data.agent?.connectionStatus === 'online' ? 'Agent 数据已刷新' : 'Agent 当前离线');
  hostOperationsStateText(data.agent?.connectionStatus === 'online' ? 'Agent 模式当前提供系统概览与监控；服务、进程和端口操作需要 Direct SSH 管理通道。' : 'Agent 已注册但当前离线，请检查目标主机服务与网络。', data.agent?.connectionStatus === 'online' ? '' : 'error');
}

function hostOperationsPage(rows, type) {
  const pageSize = HostOperationsState.pageSize[type]; const pages = Math.max(1, Math.ceil(rows.length / pageSize));
  HostOperationsState.page[type] = Math.min(Math.max(1, HostOperationsState.page[type]), pages);
  const page = HostOperationsState.page[type]; const info = $(`#hostOperations${hostOperationsTypeLabel(type)}PageInfo`);
  if (info) info.textContent = `第 ${page} / ${pages} 页 · 共 ${rows.length} 条`;
  document.querySelector(`[data-host-operations-page="${type}-prev"]`)?.toggleAttribute('disabled', page <= 1);
  document.querySelector(`[data-host-operations-page="${type}-next"]`)?.toggleAttribute('disabled', page >= pages);
  return rows.slice((page - 1) * pageSize, page * pageSize);
}
function filteredServices() { const query = String($('#hostOperationsServiceSearch')?.value || '').trim().toLowerCase(); const status = $('#hostOperationsServiceStatus')?.value || ''; return HostOperationsState.services.filter(service => (!query || `${service.name} ${service.description || ''}`.toLowerCase().includes(query)) && (!status || service.activeState === status)); }
function renderHostOperationsServices() {
  const filtered = filteredServices(); const rows = hostOperationsPage(filtered, 'services'); const target = $('#hostOperationsServices'); if (!target) return;
  if (!rows.length) return hostOperationsEmpty('#hostOperationsServices', 5, HostOperationsState.services.length ? '未找到匹配服务。' : '暂无服务数据。');
  target.innerHTML = rows.map(service => { const id = service.name; const busy = HostOperationsState.busy.has(`service:${id}`); const protectedService = ['sshd', 'sshd.service', 'ssh', 'ssh.service', 'systemd', 'systemd.service', 'systemd-logind', 'systemd-logind.service', 'network', 'network.service', 'networkmanager', 'networkmanager.service', 'winrm'].includes(String(id).toLowerCase()); return `<tr><td><strong>${hostOperationsEscape(id)}</strong>${protectedService ? '<small class="host-operation-protected">受保护</small>' : ''}</td><td>${hostOperationsBadge(service.activeState)}</td><td>${hostOperationsEscape(service.subState)}</td><td title="${hostOperationsEscape(service.description)}">${hostOperationsEscape(service.description)}</td><td><div class="host-operation-actions">${hostOperationsIconButton('bolt', `启动 ${id}`, 'service-start', id, busy || service.activeState === 'active')}${hostOperationsIconButton('stop', `停止 ${id}`, 'service-stop', id, busy || protectedService || service.activeState !== 'active', true)}${hostOperationsIconButton('refresh', `重启 ${id}`, 'service-restart', id, busy || protectedService, true)}${hostOperationsIconButton('refresh', `重新加载 ${id}`, 'service-reload', id, busy || service.activeState !== 'active')}${hostOperationsIconButton('log', `查看 ${id} 日志`, 'service-logs', id, busy)}</div></td></tr>`; }).join('');
}

function renderHostOperationsProcesses() {
  const target = $('#hostOperationsProcesses'); if (!target) return; if (!HostOperationsState.processes.length) return hostOperationsEmpty('#hostOperationsProcesses', 6, '暂无进程数据。');
  const query = String($('#hostOperationsProcessSearch')?.value || '').trim().toLowerCase(); const rows = hostOperationsPage(HostOperationsState.processes.filter(process => !query || `${process.pid} ${process.user} ${process.name} ${process.command || ''}`.toLowerCase().includes(query)), 'processes');
  target.innerHTML = rows.map(process => { const busy = HostOperationsState.busy.has(`pid:${process.pid}`); const protectedProcess = process.pid === 1 || ['systemd', 'init', 'sshd', 'system', 'registry', 'smss', 'csrss', 'wininit', 'winlogon', 'services', 'lsass'].includes(String(process.name).toLowerCase()); return `<tr><td>${hostOperationsEscape(process.pid)}</td><td><strong>${hostOperationsEscape(process.name)}</strong><small title="${hostOperationsEscape(process.command)}">${hostOperationsEscape(process.command)}</small></td><td>${hostOperationsEscape(process.user)}</td><td>${hostOperationsPercent(process.cpuPercent)}</td><td>${hostOperationsBytes(process.memoryBytes)}</td><td>${hostOperationsIconButton('stop', `终止 ${process.name} (PID ${process.pid})`, 'process-terminate', `${process.pid}:${process.name}`, busy || protectedProcess, true)}</td></tr>`; }).join('');
}

function renderHostOperationsPorts() { const target = $('#hostOperationsPorts'); if (!target) return; if (!HostOperationsState.ports.length) return hostOperationsEmpty('#hostOperationsPorts', 5, '暂无端口或连接数据。'); const query = String($('#hostOperationsPortSearch')?.value || '').trim().toLowerCase(); const rows = hostOperationsPage(HostOperationsState.ports.filter(port => !query || `${port.protocol} ${port.localAddress} ${port.remoteAddress} ${port.processName || ''} ${port.pid || ''}`.toLowerCase().includes(query)), 'ports'); target.innerHTML = rows.map(port => `<tr><td>${hostOperationsEscape(port.protocol)}</td><td>${hostOperationsBadge(port.state)}</td><td>${hostOperationsEscape(port.localAddress)}</td><td>${hostOperationsEscape(port.remoteAddress)}</td><td>${hostOperationsEscape(port.processName || port.pid)}</td></tr>`).join(''); }

function activateHostOperationsTab(tab) {
  if (!['overview', 'services', 'processes', 'ports'].includes(tab)) return;
  HostOperationsState.activeTab = tab;
  document.querySelectorAll('[data-host-operations-tab]').forEach(button => { const active = button.dataset.hostOperationsTab === tab; button.classList.toggle('active', active); button.setAttribute('aria-selected', String(active)); });
  document.querySelectorAll('[data-host-operations-pane]').forEach(pane => pane.classList.toggle('active', pane.dataset.hostOperationsPane === tab));
  loadHostOperations({ section: tab });
}

async function loadHostOperations({ section = HostOperationsState.activeTab } = {}) {
  const hostId = hostOperationsHostId(); const generation = ++HostOperationsState.generation;
  if (!hostId) { hostOperationsStatus('请选择已启用主机'); hostOperationsStateText('请选择主机后查看操作信息。', 'empty'); renderHostOperationsOverview({}); hostOperationsEmpty('#hostOperationsServices', 5, '请选择主机。'); hostOperationsEmpty('#hostOperationsProcesses', 6, '请选择主机。'); hostOperationsEmpty('#hostOperationsPorts', 5, '请选择主机。'); return; }
  hostOperationsStatus('正在加载主机操作数据...'); hostOperationsStateText('');
  const selectedHost = HostStore.list().find(host => host.id === hostId);
  if (selectedHost?.connectionMode === 'agent') {
    if (section !== 'overview') { hostOperationsStatus('Agent 模式只读'); hostOperationsStateText('Agent 模式当前提供系统概览与监控；服务、进程和端口操作需要 Direct SSH 管理通道。', 'empty'); return; }
    try { await loadAgentHostOperationsOverview(selectedHost, generation); }
    catch (error) { if (generation === HostOperationsState.generation) { hostOperationsStatus('Agent 数据加载失败'); hostOperationsStateText(error.message || 'Agent 数据加载失败。', 'error'); } }
    return;
  }
  const jobs = [];
  if (section === 'overview') jobs.push(http.get(hostOperationsUrl('/operations/overview')).then(data => ['overview', data.overview]));
  if (section === 'services') jobs.push(http.get(hostOperationsUrl('/services')).then(data => ['services', data.services]));
  if (section === 'processes') { const sort = $('#hostOperationsProcessSort')?.value || 'cpu'; jobs.push(http.get(`${hostOperationsUrl('/processes')}?sort=${encodeURIComponent(sort)}&limit=500`).then(data => ['processes', data.processes])); }
  if (section === 'ports') { const view = $('#hostOperationsPortView')?.value || 'listen'; jobs.push(http.get(`${hostOperationsUrl('/ports')}?view=${encodeURIComponent(view)}`).then(data => ['ports', data.ports])); }
  try { const results = await Promise.all(jobs); if (generation !== HostOperationsState.generation || hostId !== hostOperationsHostId()) return; results.forEach(([key, value]) => { if (key === 'overview') renderHostOperationsOverview(value || {}); else { HostOperationsState[key] = Array.isArray(value) ? value : []; if (key === 'services') renderHostOperationsServices(); if (key === 'processes') renderHostOperationsProcesses(); if (key === 'ports') renderHostOperationsPorts(); } }); hostOperationsStatus('数据已刷新'); }
  catch (error) { if (generation !== HostOperationsState.generation) return; hostOperationsStatus('加载失败'); hostOperationsStateText(error.message || '主机操作数据加载失败。', 'error'); }
}

async function runHostServiceAction(name, action) {
  const key = `service:${name}`; if (HostOperationsState.busy.has(key)) return; const labels = { start: '启动', stop: '停止', restart: '重启', reload: '重新加载' }; const send = async () => { HostOperationsState.busy.add(key); renderHostOperationsServices(); try { await http.post(hostOperationsUrl(`/services/${encodeURIComponent(name)}/${action}`), {}); showToast(`服务 ${name} 已${labels[action]}`, 'success'); await loadHostOperations({ section: 'services' }); } catch (error) { showToast(error.message, 'error'); } finally { HostOperationsState.busy.delete(key); renderHostOperationsServices(); } }; if (action === 'start' || action === 'reload') return send(); showModal({ title: `${labels[action]}服务`, message: `确定${labels[action]} ${name}？此操作可能中断正在运行的业务。`, type: 'danger', onConfirm: send });
}
async function showHostServiceLogs(name) { try { const data = await http.get(`${hostOperationsUrl(`/services/${encodeURIComponent(name)}/logs`)}?lines=100`); showModal({ title: `${name} 最近日志`, message: (data.lines || []).join('\n') || '暂无可显示的日志。', type: 'confirm', onConfirm: () => {} }); } catch (error) { showToast(error.message, 'error'); } }
function terminateHostProcess(value) { const [rawPid, ...nameParts] = String(value || '').split(':'); const pid = Number(rawPid); const name = nameParts.join(':') || '未知进程'; if (!Number.isInteger(pid)) return; showModal({ title: '终止进程', message: `确定终止 ${name} (PID ${pid})？系统将发送正常终止信号，仍可能导致业务中断。`, type: 'danger', onConfirm: async () => { const key = `pid:${pid}`; HostOperationsState.busy.add(key); renderHostOperationsProcesses(); try { const data = await http.post(hostOperationsUrl(`/processes/${pid}/terminate`), {}); showToast(data.process?.terminated ? `进程 ${pid} 已终止` : `已发送终止请求，但进程 ${pid} 仍在运行`, data.process?.terminated ? 'success' : 'info'); await loadHostOperations({ section: 'processes' }); } catch (error) { showToast(error.message, 'error'); } finally { HostOperationsState.busy.delete(key); renderHostOperationsProcesses(); } } }); }
function initHostOperations() {
  populateHostOperationsHosts();
  $('#hostOperationsHost')?.addEventListener('change', event => { HostOperationsState.hostId = event.target.value; loadHostOperations({ section: HostOperationsState.activeTab }); });
  document.querySelectorAll('[data-host-operations-tab]').forEach(button => button.addEventListener('click', () => activateHostOperationsTab(button.dataset.hostOperationsTab)));
  $('#btnRefreshHostOperations')?.addEventListener('click', () => loadHostOperations()); $('#btnRefreshHostServices')?.addEventListener('click', () => loadHostOperations({ section: 'services' })); $('#btnRefreshHostProcesses')?.addEventListener('click', () => loadHostOperations({ section: 'processes' })); $('#btnRefreshHostPorts')?.addEventListener('click', () => loadHostOperations({ section: 'ports' }));
  $('#hostOperationsServiceSearch')?.addEventListener('input', () => { HostOperationsState.page.services = 1; renderHostOperationsServices(); }); $('#hostOperationsServiceStatus')?.addEventListener('change', () => { HostOperationsState.page.services = 1; renderHostOperationsServices(); }); $('#hostOperationsProcessSearch')?.addEventListener('input', () => { HostOperationsState.page.processes = 1; renderHostOperationsProcesses(); }); $('#hostOperationsProcessSort')?.addEventListener('change', () => loadHostOperations({ section: 'processes' })); $('#hostOperationsPortSearch')?.addEventListener('input', () => { HostOperationsState.page.ports = 1; renderHostOperationsPorts(); }); $('#hostOperationsPortView')?.addEventListener('change', () => loadHostOperations({ section: 'ports' }));
  [['services', renderHostOperationsServices], ['processes', renderHostOperationsProcesses], ['ports', renderHostOperationsPorts]].forEach(([type, render]) => { $(`#hostOperations${hostOperationsTypeLabel(type)}PageSize`)?.addEventListener('change', event => { HostOperationsState.pageSize[type] = Number(event.target.value) || 20; HostOperationsState.page[type] = 1; render(); }); });
  document.querySelectorAll('[data-host-operations-page]').forEach(button => button.addEventListener('click', () => { const [type, direction] = button.dataset.hostOperationsPage.split('-'); HostOperationsState.page[type] += direction === 'next' ? 1 : -1; ({ services: renderHostOperationsServices, processes: renderHostOperationsProcesses, ports: renderHostOperationsPorts })[type](); }));
  $('#hostOperationsServices')?.addEventListener('click', event => { const button = event.target.closest('[data-host-operation]'); if (!button) return; const action = button.dataset.hostOperation; if (action === 'service-logs') showHostServiceLogs(button.dataset.hostOperationValue); else runHostServiceAction(button.dataset.hostOperationValue, action.replace('service-', '')); });
  $('#hostOperationsProcesses')?.addEventListener('click', event => { const button = event.target.closest('[data-host-operation="process-terminate"]'); if (button) terminateHostProcess(button.dataset.hostOperationValue); });
  EventBus.on('auth:changed', authenticated => { if (authenticated) populateHostOperationsHosts(); }); EventBus.on('connection:changed', () => populateHostOperationsHosts()); EventBus.on('host:changed', payload => { HostOperationsState.hostId = payload?.hostId || ''; populateHostOperationsHosts(); if ($('.tab.active')?.dataset.tab === 'operations') loadHostOperations(); });
}
