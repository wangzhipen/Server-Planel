(() => {
  const root = document.querySelector('[data-v5-website]');
  if (!root) return;
  const hostId = root.dataset.hostId || '';
  const output = root.querySelector('[data-website-output]');
  const status = root.querySelector('[data-website-status]');
  const value = (selector) => String(root.querySelector(selector)?.value || '').trim();
  const run = async (action) => {
    if (!hostId) return;
    const mutating = ['create', 'update', 'delete'].includes(action);
    if (mutating && !window.confirm(`确定执行网站${action === 'delete' ? '删除' : '配置'}操作？`)) return;
    status.textContent = '执行中';
    try {
      const response = await serverPanelApi.fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/website`, { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ area: 'website', action, domain: value('[data-website-domain]'), root: value('[data-website-root]'), proxy: value('[data-website-proxy]'), confirm: mutating }) });
      const body = await response.json().catch(() => ({}));
      if (!response.ok) throw new Error(body.message || `操作失败（${response.status}）`);
      output.textContent = body.result?.output || '操作完成';
      status.textContent = '完成';
    } catch (error) { output.textContent = error.message || '操作失败'; status.textContent = '失败'; }
  };
  root.querySelectorAll('[data-website-action]').forEach((button) => button.addEventListener('click', () => run(button.dataset.websiteAction)));
})();
