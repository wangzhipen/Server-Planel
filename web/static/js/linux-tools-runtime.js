(() => {
  const root = document.querySelector('[data-v5-linux-tool]');
  if (!root) return;
  const hostId = root.dataset.hostId || '';
  const area = root.dataset.tool || '';
  const output = root.querySelector('[data-linux-tool-output]');
  const status = root.querySelector('[data-linux-tool-status]');
  const value = (selector) => String(root.querySelector(selector)?.value || '').trim();
  const mutating = (action) => area === 'cron' && ['create', 'update', 'delete', 'run'].includes(action);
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
  const run = async (action) => {
    if (!hostId) { setState('未选择主机', true); return; }
    if (mutating(action) && !window.confirm(`确定执行计划任务操作：${action}？`)) return;
    setState('执行中');
    if (output) output.textContent = '正在通过受控 Executor 执行…';
    try {
      const response = await fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/${encodeURIComponent(area)}`, {
        method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(requestFor(action)),
      });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || `操作失败（HTTP ${response.status}）`);
      const result = body.result || {};
      if (output) output.textContent = result.output || '操作完成，但目标主机没有返回输出。';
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
