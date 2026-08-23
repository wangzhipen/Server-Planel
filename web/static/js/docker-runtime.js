(() => {
  const root = document.querySelector('[data-v5-docker]');
  if (!root) return;
  const hostId = root.dataset.hostId || '';
  const status = root.querySelector('[data-docker-status]');
  const message = root.querySelector('[data-docker-message]');
  const containers = root.querySelector('[data-docker-containers]');
  const images = root.querySelector('[data-docker-images]');
  const volumes = root.querySelector('[data-docker-volumes]');
  const logsPanel = root.querySelector('[data-docker-logs-panel]');
  const logs = root.querySelector('[data-docker-logs]');
  const logsTitle = root.querySelector('[data-docker-logs-title]');
  const composeOutput = root.querySelector('[data-docker-compose-output]');
  const esc = (value) => String(value ?? '').replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
  const api = (suffix = '') => `/api/v4/hosts/${encodeURIComponent(hostId)}/docker${suffix}`;
  async function request(url, options) {
    const response = await serverPanelApi.fetch(url, Object.assign({ credentials: 'same-origin', headers: { Accept: 'application/json' } }, options || {}));
    const body = await response.json().catch(() => ({}));
    if (!response.ok || body.success === false) throw new Error(body.message || body.error || `Docker 请求失败（${response.status}）`);
    return body;
  }
  function setSummary(host, containerRows, imageRows) {
    const set = (name, value) => { const node = root.querySelector(`[data-docker-${name}]`); if (node) node.textContent = value; };
    set('access-mode', host.accessMode === 'ssh' ? 'Direct SSH' : host.accessMode === 'agent' ? 'Agent' : '未知模式');
    set('installed', host.installed ? '已安装' : '未安装');
    set('version', host.dockerVersion || '-');
    set('running', host.running ? '运行中' : '未运行');
    set('compose', host.composeVersion || '-');
    set('container-count', String(containerRows.length));
    set('image-count', String(imageRows.length));
    status.textContent = host.status || (host.running ? 'running' : 'unavailable');
  }
  function render(snapshot) {
    const host = snapshot.host || {};
    const containerRows = Array.isArray(snapshot.containers) ? snapshot.containers : [];
    const imageRows = Array.isArray(snapshot.images) ? snapshot.images : [];
    setSummary(host, containerRows, imageRows);
    message.textContent = host.accessMode === 'ssh' ? 'Docker 数据来自 Direct SSH。' : 'Docker 数据来自 Agent。';
    containers.innerHTML = containerRows.length ? containerRows.map((row) => `<tr><td>${esc(row.name || row.containerId)}</td><td>${esc(row.image)}</td><td>${esc(row.status)}</td><td>${esc(row.ports || '-')}</td><td><div class="inline-actions"><button class="btn btn-secondary btn-sm" type="button" data-docker-action="start" data-container-id="${esc(row.containerId)}">启动</button><button class="btn btn-secondary btn-sm" type="button" data-docker-action="stop" data-container-id="${esc(row.containerId)}">停止</button><button class="btn btn-secondary btn-sm" type="button" data-docker-action="restart" data-container-id="${esc(row.containerId)}">重启</button><button class="btn btn-danger btn-sm" type="button" data-docker-action="remove" data-container-id="${esc(row.containerId)}">删除</button><button class="btn btn-secondary btn-sm" type="button" data-docker-inspect-id="${esc(row.containerId)}">详情</button><button class="btn btn-secondary btn-sm" type="button" data-docker-logs-id="${esc(row.containerId)}">日志</button></div></td></tr>`).join('') : '<tr><td colspan="5" class="empty-hint">暂无容器</td></tr>';
    images.innerHTML = imageRows.length ? imageRows.map((row) => `<tr><td>${esc(row.repository)}</td><td>${esc(row.tag)}</td><td><code>${esc(row.imageId)}</code></td><td>${esc(row.size || '-')}</td><td>${esc(row.createdAt || '-')}</td><td><button class="btn btn-danger btn-sm" type="button" data-docker-image-remove="${esc(row.imageId)}">删除</button></td></tr>`).join('') : '<tr><td colspan="6" class="empty-hint">暂无镜像</td></tr>';
    if (volumes) volumes.innerHTML = '<tr><td colspan="3" class="empty-hint">点击刷新获取 Volume</td></tr>';
  }
  async function load() {
    if (!hostId) { status.textContent = '未选择主机'; message.textContent = '请先选择已授权 Linux Agent 主机。'; return; }
    status.textContent = '加载中';
    try { render(await request(api())); }
    catch (error) { status.textContent = '不可用'; message.textContent = error.message || 'Docker 数据不可用。'; containers.innerHTML = `<tr><td colspan="5" class="empty-hint">${esc(message.textContent)}</td></tr>`; images.innerHTML = '<tr><td colspan="6" class="empty-hint">暂无数据</td></tr>'; if (volumes) volumes.innerHTML = '<tr><td colspan="3" class="empty-hint">暂无数据</td></tr>'; }
  }
  async function mutate(action, containerId) {
    if (['remove', 'stop', 'restart'].includes(action) && !window.confirm(`确定${action === 'remove' ? '删除' : action === 'stop' ? '停止' : '重启'}容器 ${containerId}？`)) return;
    status.textContent = '执行中';
    try { const body = await request(api(), { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json' }, body: JSON.stringify({ action, containerId, confirm: ['remove', 'stop', 'restart'].includes(action) }) }); message.textContent = `任务 ${body.task?.id || ''}：${body.task?.status || '已提交'}`; await load(); }
    catch (error) { status.textContent = '失败'; message.textContent = error.message || 'Docker 操作失败。'; }
  }
  async function showLogs(containerId) {
    try { const body = await request(`${api('/logs')}?containerId=${encodeURIComponent(containerId)}&tail=200`); logsPanel.hidden = false; logsTitle.textContent = `容器日志：${containerId}`; logs.textContent = (body.logs || []).join('\n'); }
    catch (error) { logsPanel.hidden = false; logs.textContent = error.message || '日志不可用'; }
  }
  async function inspect(containerId) {
    try {
      const body = await request(api(), { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json' }, body: JSON.stringify({ action: 'inspect', containerId }) });
      logsPanel.hidden = false;
      logsTitle.textContent = `容器详情：${containerId}`;
      logs.textContent = body.response?.output || 'Agent 未返回容器详情。';
    } catch (error) {
      logsPanel.hidden = false;
      logsTitle.textContent = `容器详情：${containerId}`;
      logs.textContent = error.message || '容器详情不可用';
    }
  }
  async function loadVolumes() {
    if (!volumes) return;
    try {
      const body = await request(api(), { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json' }, body: JSON.stringify({ action: 'volumes' }) });
      const rows = Array.isArray(body.response?.volumes) ? body.response.volumes : [];
      volumes.innerHTML = rows.length ? rows.map((row) => `<tr><td><code>${esc(row.name)}</code></td><td>${esc(row.driver || '-')}</td><td>${esc(row.mountpoint || '-')}</td></tr>`).join('') : '<tr><td colspan="3" class="empty-hint">暂无 Volume</td></tr>';
    } catch (error) { volumes.innerHTML = `<tr><td colspan="3" class="empty-hint">${esc(error.message || 'Volume 不可用')}</td></tr>`; }
  }
  async function removeImage(imageId) {
    if (!imageId || !window.confirm(`确定删除镜像 ${imageId}？`)) return;
    try {
      const body = await request(api(), { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json' }, body: JSON.stringify({ action: 'image_remove', imageId, confirm: true }) });
      message.textContent = `任务 ${body.task?.id || ''}：${body.task?.status || '已提交'}`;
      await load();
    } catch (error) { status.textContent = '失败'; message.textContent = error.message || '镜像删除失败'; }
  }
  async function compose(action) {
    const composeFile = root.querySelector('[data-docker-compose-file]')?.value.trim() || '';
    if (!composeFile || (action !== 'compose_ps' && !window.confirm(`确定执行 ${action}？`))) return;
    try {
      const body = await request(api(), { method: 'POST', headers: { Accept: 'application/json', 'Content-Type': 'application/json' }, body: JSON.stringify({ action, composeFile, confirm: action !== 'compose_ps' }) });
      if (composeOutput) { composeOutput.hidden = false; composeOutput.textContent = body.response?.output || `任务 ${body.task?.id || ''}：${body.task?.status || '完成'}`; }
      await load();
    } catch (error) { if (composeOutput) { composeOutput.hidden = false; composeOutput.textContent = error.message || 'Compose 操作失败'; } }
  }
  root.querySelector('[data-docker-refresh]')?.addEventListener('click', load);
  root.querySelector('[data-docker-logs-close]')?.addEventListener('click', () => { logsPanel.hidden = true; });
  root.querySelector('[data-docker-volumes-refresh]')?.addEventListener('click', loadVolumes);
  root.addEventListener('click', (event) => {
    const action = event.target.closest('[data-docker-action]');
    if (action) { mutate(action.dataset.dockerAction, action.dataset.containerId); return; }
    const logButton = event.target.closest('[data-docker-logs-id]');
    if (logButton) showLogs(logButton.dataset.dockerLogsId);
    const inspectButton = event.target.closest('[data-docker-inspect-id]');
    if (inspectButton) inspect(inspectButton.dataset.dockerInspectId);
    const imageButton = event.target.closest('[data-docker-image-remove]');
    if (imageButton) removeImage(imageButton.dataset.dockerImageRemove);
    const composeButton = event.target.closest('[data-docker-compose-action]');
    if (composeButton) compose(composeButton.dataset.dockerComposeAction);
  });
  load();
})();
