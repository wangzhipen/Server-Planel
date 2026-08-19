(() => {
  const root = document.querySelector('[data-v4-software]');
  if (!root) return;
  const $ = (selector) => root.querySelector(selector);
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const status = $('[data-software-status]');
  const message = $('[data-software-message]');
  const installedStatus = $('[data-software-installed-status]');
  const packageSelect = $('#softwarePackage');
  const versionSelect = $('#softwareVersion');
  const bundleSelect = $('#softwareBundle');
  const bundleVersionSelect = $('#softwareBundleVersion');
  let catalog = [];
  let bundles = [];
  let installedRequest = 0;

  const request = async (url, options) => {
    const response = await fetch(url, { credentials: 'same-origin', ...options });
    const body = await response.json().catch(() => ({}));
    if (!response.ok) throw new Error(body.message || '请求失败');
    return body;
  };
  const renderVersions = () => {
    const item = catalog.find((entry) => entry.ID === packageSelect.value);
    versionSelect.innerHTML = (item?.Versions || []).map((version) => `<option value="${escape(version)}">${escape(version)}</option>`).join('');
  };
  const renderBundleVersions = () => {
    const item = bundles.find((entry) => entry.ID === bundleSelect.value);
    bundleVersionSelect.innerHTML = (item?.Versions || []).map((version) => `<option value="${escape(version)}">${escape(version)}</option>`).join('');
  };
  const loadCatalog = async () => {
    const [catalogBody, bundleBody] = await Promise.all([request('/api/v4/software/catalog'), request('/api/v4/software/bundles')]);
    catalog = catalogBody.software || [];
    bundles = bundleBody.bundles || [];
    packageSelect.innerHTML = catalog.map((item) => `<option value="${escape(item.ID)}">${escape(item.Name)}</option>`).join('');
    bundleSelect.innerHTML = bundles.map((item) => `<option value="${escape(item.ID)}">${escape(item.Name)}</option>`).join('');
    renderVersions(); renderBundleVersions();
    status.textContent = '目录已就绪';
  };
  const renderTasks = (tasks) => {
    $('[data-software-tasks]').innerHTML = tasks.map((task) => {
      const terminal = ['success', 'failed', 'cancelled'].includes(String(task.Status).toLowerCase());
      const action = terminal ? `<button class="btn btn-secondary btn-sm" data-task-details="${escape(task.ID)}">日志</button>` : `<button class="btn btn-secondary btn-sm" data-task-cancel="${escape(task.ID)}">取消</button>`;
      return `<tr><td>${escape(task.Software)} ${escape(task.Version)}</td><td>${escape(task.HostName)}</td><td>${escape(task.Operation)}</td><td>${escape(task.Status)}</td><td>${escape(task.Progress)}%</td><td>${escape(task.Phase)}</td><td>${escape(task.CreatedAt)}</td><td>${action}</td></tr>`;
    }).join('') || '<tr><td colspan="8" class="empty-hint">暂无部署任务</td></tr>';
  };
  const loadTasks = async () => {
    const body = await request('/api/v4/software/tasks');
    renderTasks(body.tasks || []);
  };
  const renderInstalled = (items) => {
    $('[data-software-installed]').innerHTML = items.map((item) => `<tr><td>${escape(item.Name)}</td><td>${item.Available ? (item.Installed ? '已安装' : '未安装') : '当前主机不支持'}</td><td>${escape(item.Version || '-')}</td><td>${escape(item.Source)}</td></tr>`).join('') || '<tr><td colspan="4" class="empty-hint">未找到受控软件</td></tr>';
  };
  const loadInstalled = async () => {
    const hostId = $('#softwareHost').value;
    const requestID = ++installedRequest;
    if (!hostId) { renderInstalled([]); installedStatus.textContent = '请选择主机'; return; }
    renderInstalled([]);
    installedStatus.textContent = '查询中';
    try {
      const body = await request(`/api/v4/software/installed?hostId=${encodeURIComponent(hostId)}`);
      if (requestID !== installedRequest || $('#softwareHost').value !== hostId) return;
      renderInstalled(body.installed || []);
      installedStatus.textContent = '已更新';
    } catch (error) {
      if (requestID !== installedRequest || $('#softwareHost').value !== hostId) return;
      renderInstalled([]);
      installedStatus.textContent = error.message || '查询失败';
    }
  };
  packageSelect.addEventListener('change', renderVersions);
  bundleSelect.addEventListener('change', renderBundleVersions);
  $('[data-software-refresh]').addEventListener('click', () => loadTasks().catch((error) => { message.textContent = error.message; }));
  $('[data-software-installed-refresh]').addEventListener('click', () => { void loadInstalled(); });
  $('#softwareHost').addEventListener('change', () => { void loadInstalled(); });
  $('[data-software-preflight]').addEventListener('click', async () => {
    message.textContent = '正在执行预检';
    try {
      const body = await request('/api/v4/software/preflight', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hostId: $('#softwareHost').value, softwareId: packageSelect.value, version: versionSelect.value, targetDir: $('#softwareTarget').value }) });
      const preflight = body.preflight || {};
      message.textContent = preflight.available ? `预检通过：支持 ${preflight.software.length} 个受控软件` : `预检未通过：${preflight.reason || '部署能力不可用'}`;
    } catch (error) { message.textContent = error.message; }
  });
  $('[data-software-submit]').addEventListener('click', async () => {
    const payload = { hostId: $('#softwareHost').value, operation: $('#softwareOperation').value, softwareId: packageSelect.value, version: versionSelect.value, targetDir: $('#softwareTarget').value };
    message.textContent = '正在创建任务';
    try {
      const created = await request('/api/v4/software/tasks', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(payload) });
      await request(`/api/v4/software/tasks/${encodeURIComponent(created.task.ID)}/start`, { method: 'POST' });
      message.textContent = '部署已启动'; await loadTasks();
    } catch (error) { message.textContent = error.message; }
  });
  $('[data-software-plan]').addEventListener('click', async () => {
    try {
      const body = await request('/api/v4/software/bundles/plan', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ bundleId: bundleSelect.value, version: bundleVersionSelect.value, targetDir: $('#softwareTarget').value }) });
      $('[data-software-plan-output]').textContent = JSON.stringify(body.plan, null, 2);
    } catch (error) { $('[data-software-plan-output]').textContent = error.message; }
  });
  $('[data-software-bundle-deploy]').addEventListener('click', async () => {
    message.textContent = '正在提交 bundle 部署';
    try {
      const body = await request('/api/v4/software/bundles/deploy', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hostId: $('#softwareHost').value, bundleId: bundleSelect.value, version: bundleVersionSelect.value, targetDir: $('#softwareTarget').value }) });
      message.textContent = `已提交 ${body.deployment?.tasks?.length || 0} 个顺序部署任务`;
      await loadTasks();
    } catch (error) { message.textContent = error.message; }
  });
  root.addEventListener('click', async (event) => {
    const cancel = event.target.closest('[data-task-cancel]');
    const details = event.target.closest('[data-task-details]');
    try {
      if (cancel) { await request(`/api/v4/software/tasks/${encodeURIComponent(cancel.dataset.taskCancel)}/cancel`, { method: 'POST' }); await loadTasks(); }
      if (details) {
        const body = await request(`/api/v4/software/tasks/${encodeURIComponent(details.dataset.taskDetails)}/logs`);
        $('[data-software-detail]').hidden = false;
        $('[data-software-logs]').textContent = (body.logs || []).map((log) => `[${log.Stream}] ${log.Message}`).join('\n') || '暂无日志';
      }
    } catch (error) { message.textContent = error.message; }
  });
  $('[data-software-detail-close]').addEventListener('click', () => { $('[data-software-detail]').hidden = true; });
  loadCatalog().then(async () => { await loadTasks(); void loadInstalled(); }).catch((error) => { status.textContent = '不可用'; message.textContent = error.message; });
  window.setInterval(() => loadTasks().catch(() => {}), 3000);
})();
