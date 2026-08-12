/** Host Operations UI: Host-ID-scoped overview, services, processes, and ports. */
const HostOperationsState = {
  hostId: '', generation: 0, services: [], processes: [], ports: [], busy: new Set(),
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

function filteredServices() { const query = String($('#hostOperationsServiceSearch')?.value || '').trim().toLowerCase(); return HostOperationsState.services.filter(service => !query || `${service.name} ${service.description || ''}`.toLowerCase().includes(query)); }
function renderHostOperationsServices() {
  const rows = filteredServices(); const target = $('#hostOperationsServices'); if (!target) return;
  if (!rows.length) return hostOperationsEmpty('#hostOperationsServices', 5, HostOperationsState.services.length ? '未找到匹配服务。' : '暂无服务数据。');
  target.innerHTML = rows.map(service => { const id = service.name; const busy = HostOperationsState.busy.has(`service:${id}`); const protectedService = ['sshd', 'sshd.service', 'ssh', 'ssh.service', 'systemd', 'systemd.service', 'systemd-logind', 'systemd-logind.service', 'network', 'network.service', 'networkmanager', 'networkmanager.service', 'winrm'].includes(String(id).toLowerCase()); return `<tr><td><strong>${hostOperationsEscape(id)}</strong>${protectedService ? '<small class="host-operation-protected">受保护</small>' : ''}</td><td>${hostOperationsBadge(service.activeState)}</td><td>${hostOperationsEscape(service.subState)}</td><td title="${hostOperationsEscape(service.description)}">${hostOperationsEscape(service.description)}</td><td><div class="host-operation-actions">${hostOperationsIconButton('bolt', `启动 ${id}`, 'service-start', id, busy || service.activeState === 'active')}${hostOperationsIconButton('stop', `停止 ${id}`, 'service-stop', id, busy || protectedService || service.activeState !== 'active', true)}${hostOperationsIconButton('refresh', `重启 ${id}`, 'service-restart', id, busy || protectedService, true)}${hostOperationsIconButton('refresh', `重新加载 ${id}`, 'service-reload', id, busy || service.activeState !== 'active')}${hostOperationsIconButton('log', `查看 ${id} 日志`, 'service-logs', id, busy)}</div></td></tr>`; }).join('');
}

function renderHostOperationsProcesses() {
  const target = $('#hostOperationsProcesses'); if (!target) return; if (!HostOperationsState.processes.length) return hostOperationsEmpty('#hostOperationsProcesses', 6, '暂无进程数据。');
  target.innerHTML = HostOperationsState.processes.map(process => { const busy = HostOperationsState.busy.has(`pid:${process.pid}`); const protectedProcess = process.pid === 1 || ['systemd', 'init', 'sshd', 'system', 'registry', 'smss', 'csrss', 'wininit', 'winlogon', 'services', 'lsass'].includes(String(process.name).toLowerCase()); return `<tr><td>${hostOperationsEscape(process.pid)}</td><td><strong>${hostOperationsEscape(process.name)}</strong></td><td>${hostOperationsEscape(process.user)}</td><td>${hostOperationsPercent(process.cpuPercent)}</td><td>${hostOperationsBytes(process.memoryBytes)}</td><td>${hostOperationsIconButton('stop', `终止 ${process.name} (PID ${process.pid})`, 'process-terminate', `${process.pid}:${process.name}`, busy || protectedProcess, true)}</td></tr>`; }).join('');
}

function renderHostOperationsPorts() { const target = $('#hostOperationsPorts'); if (!target) return; if (!HostOperationsState.ports.length) return hostOperationsEmpty('#hostOperationsPorts', 5, '暂无端口或连接数据。'); target.innerHTML = HostOperationsState.ports.map(port => `<tr><td>${hostOperationsEscape(port.protocol)}</td><td>${hostOperationsBadge(port.state)}</td><td>${hostOperationsEscape(port.localAddress)}</td><td>${hostOperationsEscape(port.remoteAddress)}</td><td>${hostOperationsEscape(port.processName || port.pid)}</td></tr>`).join(''); }

async function loadHostOperations({ section = 'all' } = {}) {
  const hostId = hostOperationsHostId(); const generation = ++HostOperationsState.generation;
  if (!hostId) { hostOperationsStatus('请选择已启用主机'); hostOperationsStateText('请选择主机后查看操作信息。', 'empty'); renderHostOperationsOverview({}); hostOperationsEmpty('#hostOperationsServices', 5, '请选择主机。'); hostOperationsEmpty('#hostOperationsProcesses', 6, '请选择主机。'); hostOperationsEmpty('#hostOperationsPorts', 5, '请选择主机。'); return; }
  hostOperationsStatus('正在加载主机操作数据...'); hostOperationsStateText('');
  const jobs = [];
  if (section === 'all' || section === 'overview') jobs.push(http.get(hostOperationsUrl('/operations/overview')).then(data => ['overview', data.overview]));
  if (section === 'all' || section === 'services') jobs.push(http.get(hostOperationsUrl('/services')).then(data => ['services', data.services]));
  if (section === 'all' || section === 'processes') { const sort = $('#hostOperationsProcessSort')?.value || 'cpu'; const search = $('#hostOperationsProcessSearch')?.value.trim() || ''; jobs.push(http.get(`${hostOperationsUrl('/processes')}?sort=${encodeURIComponent(sort)}&limit=100&search=${encodeURIComponent(search)}`).then(data => ['processes', data.processes])); }
  if (section === 'all' || section === 'ports') { const view = $('#hostOperationsPortView')?.value || 'listen'; jobs.push(http.get(`${hostOperationsUrl('/ports')}?view=${encodeURIComponent(view)}`).then(data => ['ports', data.ports])); }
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
  $('#hostOperationsHost')?.addEventListener('change', event => { HostOperationsState.hostId = event.target.value; loadHostOperations(); });
  $('#btnRefreshHostOperations')?.addEventListener('click', () => loadHostOperations()); $('#btnRefreshHostServices')?.addEventListener('click', () => loadHostOperations({ section: 'services' })); $('#btnRefreshHostProcesses')?.addEventListener('click', () => loadHostOperations({ section: 'processes' })); $('#btnRefreshHostPorts')?.addEventListener('click', () => loadHostOperations({ section: 'ports' }));
  $('#hostOperationsServiceSearch')?.addEventListener('input', renderHostOperationsServices); $('#hostOperationsProcessSearch')?.addEventListener('change', () => loadHostOperations({ section: 'processes' })); $('#hostOperationsProcessSort')?.addEventListener('change', () => loadHostOperations({ section: 'processes' })); $('#hostOperationsPortView')?.addEventListener('change', () => loadHostOperations({ section: 'ports' }));
  $('#hostOperationsServices')?.addEventListener('click', event => { const button = event.target.closest('[data-host-operation]'); if (!button) return; const action = button.dataset.hostOperation; if (action === 'service-logs') showHostServiceLogs(button.dataset.hostOperationValue); else runHostServiceAction(button.dataset.hostOperationValue, action.replace('service-', '')); });
  $('#hostOperationsProcesses')?.addEventListener('click', event => { const button = event.target.closest('[data-host-operation="process-terminate"]'); if (button) terminateHostProcess(button.dataset.hostOperationValue); });
  EventBus.on('auth:changed', authenticated => { if (authenticated) populateHostOperationsHosts(); }); EventBus.on('connection:changed', () => populateHostOperationsHosts()); EventBus.on('host:changed', payload => { HostOperationsState.hostId = payload?.hostId || ''; populateHostOperationsHosts(); if ($('.tab.active')?.dataset.tab === 'operations') loadHostOperations(); });
}
