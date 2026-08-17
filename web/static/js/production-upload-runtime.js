// Thin upload-panel runtime. Go owns host authorization; the browser only
// streams selected bytes through the purpose-bound Agent file tunnel.
(() => {
  const picker = document.querySelector('#fileInput');
  const list = document.querySelector('#uploadList');
  const upload = document.querySelector('#btnUpload');
  const clear = document.querySelector('#btnClearFiles');
  if (!picker || !list || !upload || !clear) return;
  let files = [];
  let socket;
  let mode = 'server';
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
    setHint(mode === 'remote' ? '当前 SSH 主机：上传通过 Go Agent Tunnel 发送。' : '该上传目标尚未接入 Go 上传会话。');
  }));
  document.querySelector('#dropZone')?.addEventListener('click', event => { if (event.target !== picker) picker.click(); });
  document.querySelector('#dropZone')?.addEventListener('dragover', event => { event.preventDefault(); });
  document.querySelector('#dropZone')?.addEventListener('drop', event => { event.preventDefault(); files = [...(event.dataTransfer?.files || [])]; render(); });
  const connect = () => new Promise((resolve, reject) => {
    const hostID = selectedHost();
    if (!hostID) return reject(new Error('请先选择当前服务器'));
    const endpoint = new URL(`/ws/v4/agent?hostId=${encodeURIComponent(hostID)}&purpose=file`, location.origin);
    endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    socket = new WebSocket(endpoint);
    socket.onopen = () => resolve();
    socket.onerror = () => reject(new Error('Agent Tunnel 连接失败'));
    socket.onclose = () => { socket = undefined; };
  });
  const send = request => {
    if (!socket || socket.readyState !== WebSocket.OPEN) throw new Error('Agent Tunnel 已断开');
    socket.send(JSON.stringify({ type: 'file', request }));
  };
  const sha256 = async file => {
    const bytes = new Uint8Array(await file.arrayBuffer());
    const digest = await crypto.subtle.digest('SHA-256', bytes);
    return Array.from(new Uint8Array(digest), value => value.toString(16).padStart(2, '0')).join('');
  };
  upload.addEventListener('click', async () => {
    if (mode !== 'remote') { setHint('当前上传目标尚未接入 Go 上传会话。'); return; }
    const hostID = selectedHost();
    if (!hostID || files.length === 0) { setHint('请先选择当前服务器和文件。'); return; }
    const directory = document.querySelector('#uploadDir')?.value.trim() || '';
    upload.disabled = true;
    try {
      await connect();
      for (const file of files) {
        const target = `${directory.replace(/[\\/]+$/, '')}/${file.name}`.replace(/^\//, '/');
        const digest = await sha256(file);
        send({ action: 'upload.begin', path: target, size: file.size, offset: 0 });
        for (let offset = 0, sequence = 0; offset < file.size; offset += 65536, sequence += 1) {
          const part = new Uint8Array(await file.slice(offset, offset + 65536).arrayBuffer());
          let raw = ''; for (const byte of part) raw += String.fromCharCode(byte);
          send({ action: 'upload.chunk', path: target, offset, sequence, data: btoa(raw) });
          document.querySelector('#progressFill').style.width = `${Math.round((offset + part.length) * 100 / file.size)}%`;
          document.querySelector('#progressText').textContent = `${Math.round((offset + part.length) * 100 / file.size)}%`;
          await new Promise(requestAnimationFrame);
        }
        send({ action: 'upload.finalize', path: target, checksum: digest });
      }
      setHint('文件已通过 Agent Tunnel 发送。');
    } catch (error) {
      setHint(error.message || '上传失败');
    } finally {
      socket?.close(); socket = undefined; upload.disabled = files.length === 0;
    }
  });
})();
