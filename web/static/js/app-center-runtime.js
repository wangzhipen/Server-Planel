(() => {
  const root = document.querySelector('[data-v5-app-center]');
  if (!root) return;
  const hostId = root.dataset.hostId || '';
  const list = root.querySelector('[data-app-center-list]');
  const status = root.querySelector('[data-app-center-status]');
  const output = root.querySelector('[data-app-center-output]');
  const esc = (value) => String(value ?? '').replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
  const load = async () => {
    try {
      const query = new URLSearchParams(); const search = root.querySelector('[data-app-center-query]')?.value?.trim(); const category = root.querySelector('[data-app-center-category]')?.value || ''; if (search) query.set('q', search); if (category) query.set('category', category);
      const response = await serverPanelApi.fetch(`/api/v4/apps/catalog${query.toString() ? `?${query}` : ''}`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || `模板加载失败（${response.status}）`);
      const templates = Array.isArray(body.templates) ? body.templates : [];
      list.innerHTML = templates.length ? templates.map((item) => `<article class="card"><div class="panel-heading"><div><h3>${esc(item.name)} <small>v${esc(item.version || '-')}</small></h3><p class="panel-subtitle">${esc(item.category || '应用')} · ${esc(item.author || '未知作者')} · 评分 ${esc(item.rating || '-')}</p><p>${esc(item.description)}</p></div><span class="ui-status-badge">${esc(item.id)}</span></div><p>服务：${esc((item.services || []).join('、'))}</p><p>镜像：${esc((item.images || []).join('、') || '由模板提供')}</p><p class="connection-note">Compose：<code>${esc(item.composePath)}</code></p><div class="inline-actions"><button class="btn btn-secondary btn-sm" type="button" data-app-plan="${esc(item.id)}">查看详情</button><button class="btn btn-primary btn-sm" type="button" data-app-deploy="${esc(item.composePath)}">部署</button></div></article>`).join('') : '<p class="empty-hint">暂无可用应用模板。</p>';
      status.textContent = '已加载';
    } catch (error) { status.textContent = '失败'; list.innerHTML = `<p class="empty-hint">${esc(error.message || '应用模板不可用')}</p>`; }
  };
  const showPlan = async (id) => {
    try {
      const response = await serverPanelApi.fetch(`/api/v4/apps/catalog?id=${encodeURIComponent(id)}`, { credentials: 'same-origin', headers: { Accept: 'application/json' } });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || '模板读取失败');
      const item = body.template || {};
      output.hidden = false;
      output.textContent = `${item.name} v${item.version || '-'}\n服务：${(item.services || []).join(', ')}\n镜像：${(item.images || []).join(', ') || '-'}\n端口：${(item.ports || []).join(', ') || '-'}\nVolume：${(item.volumes || []).join(', ') || '-'}\n依赖：${(item.dependencies || []).join(', ') || '无'}\nCompose：${item.composePath}\n需要环境变量：${(item.requires || []).join(', ') || '无'}`;
    } catch (error) { output.hidden = false; output.textContent = error.message || '模板读取失败'; }
  };
  const deploy = (composeFile) => {
    if (!hostId) { output.hidden = false; output.textContent = '请先选择已授权主机。'; return; }
    const url = `/api/v4/hosts/${encodeURIComponent(hostId)}/docker`;
    if (!window.confirm('确定通过受控 Docker Compose 启动该应用？')) return;
    serverPanelApi.fetch(url, { method: 'POST', credentials: 'same-origin', headers: { Accept: 'application/json', 'Content-Type': 'application/json' }, body: JSON.stringify({ action: 'compose_up', composeFile, confirm: true }) }).then(async (response) => {
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || `部署失败（${response.status}）`);
      output.hidden = false;
      output.textContent = `任务 ${body.task?.id || ''}：${body.task?.status || '已提交'}\n请在任务中心查看日志。`;
    }).catch((error) => { output.hidden = false; output.textContent = error.message || '部署失败'; });
  };
  root.addEventListener('click', (event) => {
    const plan = event.target.closest('[data-app-plan]');
    if (plan) showPlan(plan.dataset.appPlan);
    const button = event.target.closest('[data-app-deploy]');
    if (button) deploy(button.dataset.appDeploy);
  });
  root.querySelector('[data-app-center-search]')?.addEventListener('click', load);
  load();
})();
