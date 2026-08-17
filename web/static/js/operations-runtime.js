(() => {
  const root = document.querySelector('[data-v4-operations]');
  if (!root) return;
  const hostId = root.dataset.hostId;
  const area = root.dataset.area;
  const action = root.querySelector('[data-operation-action]');
  const name = root.querySelector('[data-operation-name]');
  const pid = root.querySelector('[data-operation-pid]');
  const confirm = root.querySelector('[data-operation-confirm]');
  const output = root.querySelector('[data-operation-output]');
  const status = root.querySelector('[data-operation-status]');
  const run = root.querySelector('[data-operation-run]');
  const setStatus = value => { if (status) status.textContent = value; };
  run?.addEventListener('click', async () => {
    if (!hostId) { setStatus('请先选择主机'); return; }
    setStatus('执行中');
    run.disabled = true;
    try {
      const response = await fetch(`/api/v4/hosts/${encodeURIComponent(hostId)}/${encodeURIComponent(area === 'overview' ? 'operations' : area)}`, {
        method: 'POST', credentials: 'same-origin', headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({area: area === 'overview' ? 'overview' : area, action: action?.value || 'get', name: name?.value || '', pid: Number(pid?.value || 0), confirm: Boolean(confirm?.checked)})
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.message || '操作失败');
      output.textContent = body.result?.output || '操作完成，但没有返回输出。';
      setStatus('完成');
    } catch (error) {
      output.textContent = error.message;
      setStatus('失败');
    } finally { run.disabled = false; }
  });
  root.querySelector('[data-operation-clear]')?.addEventListener('click', () => { output.textContent = ''; setStatus('就绪'); });
})();
