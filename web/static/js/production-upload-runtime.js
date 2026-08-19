// Thin upload-panel runtime. Go owns host authorization; the browser only
// streams selected bytes through the purpose-bound Agent file tunnel.
(() => {
  const picker = document.querySelector('#fileInput');
  const list = document.querySelector('#uploadList');
  const upload = document.querySelector('#btnUpload');
  const clear = document.querySelector('#btnClearFiles');
  const uploadRoot = document.querySelector('[data-v4-upload]');
  if (!picker || !list || !upload || !clear) return;
  let files = [];
  let socket;
  let pending;
  let mode = 'remote';
  const chunkBytes = 32 * 1024;
  const requestTimeout = 30_000;
  const selectedHost = () => document.querySelector('#globalHostSelector')?.value || '';
  const setHint = text => { const hint = document.querySelector('#uploadLocationHint'); if (hint) hint.textContent = text; };
  const render = () => {
    list.innerHTML = files.map(file => `<div class="upload-item"><span>${String(file.name).replace(/[&<>\"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','\"':'&quot;',"'":'&#39;'}[c]))}</span><span>${file.size} bytes</span></div>`).join('');
    upload.disabled = files.length === 0;
  };
  picker.addEventListener('change', () => { files = [...picker.files]; render(); });
  clear.addEventListener('click', () => { files = []; picker.value = ''; render(); });
  document.querySelectorAll('[data-mode]').forEach(button => button.addEventListener('click', () => {
    mode = button.dataset.mode || 'server';
    document.querySelectorAll('[data-mode]').forEach(item => item.classList.toggle('active', item === button));
    setHint(mode === 'remote' ? '当前主机：上传通过 Go Agent Tunnel 发送。' : '该上传目标尚未配置；请选择当前主机。');
  }));
  document.querySelectorAll('[data-mode]').forEach(item => item.classList.toggle('active', item.dataset.mode === mode));
  setHint('当前主机：上传通过 Go 文件通道发送。');
  document.querySelector('#dropZone')?.addEventListener('click', event => { if (event.target !== picker) picker.click(); });
  document.querySelector('#dropZone')?.addEventListener('dragover', event => { event.preventDefault(); });
  document.querySelector('#dropZone')?.addEventListener('drop', event => { event.preventDefault(); files = [...(event.dataTransfer?.files || [])]; render(); });
  const connect = () => new Promise((resolve, reject) => {
    const hostID = selectedHost();
    if (!hostID) return reject(new Error('请先选择当前服务器'));
    const transport = uploadRoot?.dataset.uploadUrl;
    if (!transport) return reject(new Error('当前主机未配置 Go 文件传输'));
    const endpoint = new URL(transport, location.origin);
    endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    socket = new WebSocket(endpoint);
    socket.onopen = () => resolve();
    socket.onerror = () => reject(new Error('Agent Tunnel 连接失败'));
    socket.onclose = () => {
      const active = takePending(); socket = undefined;
      active?.reject(new Error('Agent Tunnel 已断开'));
    };
    socket.onmessage = event => {
      let frame;
      try { frame = JSON.parse(event.data); } catch { return; }
      if (frame.type === 'error') {
        const active = takePending();
        active?.reject(new Error(frame.error || 'Agent 文件操作失败'));
        return;
      }
      if (frame.type !== 'data' || !pending) return;
      if (frame.payload?.action !== pending.action || (pending.sequence !== undefined && frame.payload?.sequence !== pending.sequence)) return;
      const active = takePending();
      if (frame.payload?.error) { active.reject(new Error(frame.payload.error)); return; }
      active.resolve(frame.payload || {});
    };
  });
  const send = request => {
    if (!socket || socket.readyState !== WebSocket.OPEN) throw new Error('Agent Tunnel 已断开');
    socket.send(JSON.stringify({ type: 'file', request }));
  };
  const takePending = () => {
    const active = pending; pending = undefined;
    if (active) window.clearTimeout(active.timer);
    return active;
  };
  const request = value => new Promise((resolve, reject) => {
    if (pending) { reject(new Error('上传请求仍在处理中')); return; }
    const active = { resolve, reject, action: value.action, sequence: value.sequence, timer: undefined };
    active.timer = window.setTimeout(() => { if (pending === active) { pending = undefined; reject(new Error('Agent 文件操作超时')); } }, requestTimeout);
    pending = active;
    try { send(value); } catch (error) { takePending(); reject(error); }
  });
  upload.addEventListener('click', async () => {
    if (mode !== 'remote') { setHint('请选择当前主机作为上传目标。'); return; }
    const hostID = selectedHost();
    if (!hostID || files.length === 0) { setHint('请先选择当前服务器和文件。'); return; }
    const directory = document.querySelector('#uploadDir')?.value.trim() || '';
    upload.disabled = true;
    try {
      await connect();
      for (const file of files) {
        const target = `${directory.replace(/[\\/]+$/, '')}/${file.name}`.replace(/^\//, '/');
        const begun = await request({ action: 'upload.begin', path: target, size: file.size, offset: 0 });
        if (!begun.success) throw new Error('无法创建上传会话');
        for (let offset = 0, sequence = 0; offset < file.size; offset += chunkBytes, sequence += 1) {
          const part = new Uint8Array(await file.slice(offset, offset + chunkBytes).arrayBuffer());
          let raw = ''; for (const byte of part) raw += String.fromCharCode(byte);
          const acknowledged = await request({ action: 'upload.chunk', path: target, offset, sequence, data: btoa(raw) });
          if (!acknowledged.success || acknowledged.sequence !== sequence) throw new Error('上传分块未确认');
          document.querySelector('#progressFill').style.width = `${Math.round((offset + part.length) * 100 / file.size)}%`;
          document.querySelector('#progressText').textContent = `${Math.round((offset + part.length) * 100 / file.size)}%`;
          await new Promise(requestAnimationFrame);
        }
        const finalized = await request({ action: 'upload.finalize', path: target });
        if (!finalized.success || !finalized.checksum) throw new Error('上传校验未通过');
      }
      setHint('文件已通过 Agent Tunnel 发送。');
    } catch (error) {
      setHint(error.message || '上传失败');
    } finally {
      socket?.close(); socket = undefined; upload.disabled = files.length === 0;
    }
  });
})();
