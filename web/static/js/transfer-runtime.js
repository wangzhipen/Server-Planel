(() => {
  const root = document.querySelector('[data-v4-transfers]');
  if (!root) return;
  const list = root.querySelector('[data-transfer-list]');
  const status = root.querySelector('[data-transfer-status]');
  const escape = (value) => String(value ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
  const load = async () => {
    const response = await fetch('/api/v4/transfers', { credentials: 'same-origin' });
    const body = await response.json();
    if (!response.ok) throw new Error(body.message || 'transfer list failed');
    list.innerHTML = (body.tasks || []).map((task) => {
      const percent = task.Size > 0 ? Math.min(100, task.Transferred * 100 / task.Size).toFixed(0) : '0';
      const action = task.Status === 'running' ? `<button class="btn" data-action="cancel" data-id="${escape(task.ID)}">&#21462;&#28040;</button>` : task.Status === 'interrupted' ? `<button class="btn" data-action="resume" data-id="${escape(task.ID)}">&#24674;&#22797;</button>` : '';
      return `<div class="task"><span>${escape(task.SourcePath)} &rarr; ${escape(task.DestinationPath)}</span><span>${percent}%</span><strong>${escape(task.Status)}</strong><span>${action}</span></div>`;
    }).join('') || '<p class="muted">&#26242;&#26080;&#20219;&#21153;</p>';
  };
  root.querySelector('[data-transfer-form]').addEventListener('submit', async (event) => {
    event.preventDefault(); status.textContent = '\u6b63\u5728\u521b\u5efa';
    const data = new FormData(event.currentTarget);
    const task = { SourceType: 'agent', SourceHostID: data.get('sourceHostId'), SourcePath: data.get('sourcePath'), DestinationType: 'agent', DestinationHostID: data.get('destinationHostId'), DestinationPath: data.get('destinationPath'), Size: Number(data.get('size')), Checksum: data.get('checksum') };
    try {
      let response = await fetch('/api/v4/transfers', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(task) });
      let body = await response.json(); if (!response.ok) throw new Error(body.message || 'create failed');
      response = await fetch(`/api/v4/transfers/${encodeURIComponent(body.task.ID)}/start`, { method: 'POST', credentials: 'same-origin' });
      body = await response.json(); if (!response.ok) throw new Error(body.message || 'start failed');
      status.textContent = '\u4f20\u8f93\u5df2\u542f\u52a8'; await load();
    } catch (error) { status.textContent = error.message; }
  });
  root.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-action]'); if (!button) return;
    const response = await fetch(`/api/v4/transfers/${encodeURIComponent(button.dataset.id)}/${button.dataset.action}`, { method: 'POST', credentials: 'same-origin' });
    if (!response.ok) status.textContent = '\u4efb\u52a1\u64cd\u4f5c\u5931\u8d25'; await load();
  });
  root.querySelector('[data-transfer-refresh]').addEventListener('click', load);
  load().catch(() => { status.textContent = '\u4efb\u52a1\u52a0\u8f7d\u5931\u8d25'; });
  window.setInterval(load, 2000);
})();
