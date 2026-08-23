(() => {
  const root = document.querySelector('[data-v5-linux-tool]');
  if (!root) return;
  const hostId = root.dataset.hostId || '';
  const area = root.dataset.tool || '';
  const output = root.querySelector('[data-linux-tool-output]');
  const status = root.querySelector('[data-linux-tool-status]');
  const value = (selector) => String(root.querySelector(selector)?.value || '').trim();
  if (area === 'database') {
    const actions = root.querySelector('.inline-actions');
    if (actions && !actions.querySelector('[data-linux-tool-action="size"]')) {
      const button = document.createElement('button');
      button.type = 'button'; button.className = 'btn btn-secondary btn-sm';
      button.dataset.linuxToolAction = 'size'; button.textContent = '数据库容量';
      actions.appendChild(button);
    }
  }
  const mutating = (action) => (area === 'cron' && ['create', 'update', 'delete', 'run'].includes(action))
    || (area === 'database' && ['create_database', 'delete_database', 'create_user', 'backup', 'restore'].includes(action));
  const setState = (text, failed = false) => {
    if (status) { status.textContent = text; status.dataset.state = failed ? 'error' : 'ok'; }
  };
  const requestFor = (action) => ({
    area,
    action,
    name: value('[data-cron-name]'),
    schedule: value('[data-cron-schedule]'),
    command: value('[data-cron-command]'),
    scope: value('[data-cron-scope]') || 'user',
    user: value('[data-cron-user]'),
    confirm: mutating(action),
  });
  const databaseRequest = (action) => {
    const engine = value('[data-database-engine]') || 'mysql';
    const credentialId = value('[data-database-credential]');
    const database = value('[data-database-name]');
    const user = value('[data-database-user]');
    const password = value('[data-database-password]');
    const query = new URLSearchParams({ engine, credentialId });
    if (action === 'size') { query.set('action', 'size'); query.set('database', database); return { method: 'GET', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database?${query}` }; }
    if (action === 'list_databases') return { method: 'GET', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database/databases?${query}` };
    if (action === 'list_users') return { method: 'GET', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database/users?${query}` };
    if (action === 'delete_database') return { method: 'DELETE', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database/databases/${encodeURIComponent(database)}?${query}` };
    if (action === 'create_database') return { method: 'POST', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database/databases`, body: { engine, credentialId, database, confirm: true } };
    if (action === 'create_user') return { method: 'POST', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database/users`, body: { engine, credentialId, user, password, confirm: true } };
    if (action === 'backup') return { method: 'POST', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database/backup`, body: { engine, credentialId, database, confirm: true } };
    return { method: 'POST', url: `/api/v4/hosts/${encodeURIComponent(hostId)}/database`, body: { area: 'database', action, engine, credentialId, database, user, password, confirm: mutating(action) } };
  };
  const run = async (action) => {
    if (!hostId) { setState('未选择主机', true); return; }
    if (mutating(action) && !window.confirm(`确定执行${area === 'database' ? '数据库' : '计划任务'}操作：${action}？`)) return;
    setState('执行中');
    if (output) output.textContent = '正在通过受控 Executor 执行…';
    try {
      const database = area === 'database' ? databaseRequest(action) : null;
      const response = await serverPanelApi.fetch(database?.url || `/api/v4/hosts/${encodeURIComponent(hostId)}/${encodeURIComponent(area)}`, {
        method: database?.method || 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
        body: database?.method === 'GET' || database?.method === 'DELETE' ? undefined : JSON.stringify(database?.body || requestFor(action)),
      });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || `操作失败（HTTP ${response.status}）`);
      const result = body.result || {};
      if (output) output.textContent = result.output || body.response?.output || body.output || body.response?.databases?.map((item) => item.name).join('\n') || body.response?.users?.map((item) => item.name).join('\n') || (body.backup ? `备份已创建：${body.backup.id}（SHA256 ${body.backup.sha256}）` : '操作完成，但目标主机没有返回输出。');
      setState('完成');
    } catch (error) {
      if (output) output.textContent = error?.message || '操作失败';
      setState('失败', true);
    }
  };
  root.querySelectorAll('[data-linux-tool-action]').forEach((button) => {
    button.addEventListener('click', () => run(button.dataset.linuxToolAction));
  });
})();
