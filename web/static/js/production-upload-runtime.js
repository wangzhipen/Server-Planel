// Thin upload-panel runtime. Go owns host authorization; the browser only
// streams selected bytes through the purpose-bound Agent file tunnel.
// Visual markup mirrors the legacy js/uploader.js + js/directory.js output.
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
  const dirHistoryKey = 'panel_dir_history';
  const dirPresets = [
    { label: '根目录', value: '' },
    { label: '视频', value: 'videos/' },
    { label: '图片', value: 'images/' },
    { label: '文档', value: 'docs/' },
    { label: '备份', value: 'backup/' },
  ];
  const selectedHost = () => document.querySelector('#globalHostSelector')?.value || '';
  const setHint = text => { const hint = document.querySelector('#uploadLocationHint'); if (hint) hint.textContent = text; };
  const escape = value => String(value ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]);
  const formatSize = bytes => {
    if (!Number.isFinite(bytes) || bytes <= 0) return '0 B';
    const units = ['B', 'KB', 'MB', 'GB', 'TB'];
    const index = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)));
    return `${(bytes / 1024 ** index).toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
  };
  const sanitizeDirPath = value => String(value || '').replace(/\\/g, '/').replace(/\/{2,}/g, '/').replace(/(^|[^/])\.\.($|\/)/g, '$1$2');
  const render = () => {
    const summary = document.querySelector('#uploadSummary');
    if (!files.length) {
      list.innerHTML = '';
      if (summary) summary.hidden = true;
      upload.disabled = true;
      return;
    }
    const totalSize = files.reduce((total, file) => total + file.size, 0);
    if (summary) { summary.hidden = false; summary.textContent = `已选 ${files.length} 个文件 · ${formatSize(totalSize)}`; }
    list.innerHTML = files.map((file, index) => `<div class="upload-item"><span>📄</span><span class="name">${escape(file.name)}</span><span class="size">${formatSize(file.size)}</span><button type="button" class="remove" data-remove-index="${index}" aria-label="移除文件">✕</button></div>`).join('');
    list.querySelectorAll('[data-remove-index]').forEach(button => button.addEventListener('click', () => { files = files.filter((_, index) => index !== Number(button.dataset.removeIndex)); render(); }));
    upload.disabled = false;
  };
  const renderDirPresets = () => {
    const container = document.querySelector('#dirPresets');
    if (!container) return;
    container.innerHTML = dirPresets.map(preset => `<button class="dir-preset-btn" type="button" data-dir="${escape(preset.value)}" title="${escape(preset.label)}">${escape(preset.label)}</button>`).join('');
    container.querySelectorAll('[data-dir]').forEach(button => button.addEventListener('click', () => {
      const input = document.querySelector('#uploadDir');
      if (input) { input.value = button.dataset.dir; input.dispatchEvent(new Event('input', { bubbles: true })); }
    }));
  };
  const loadDirHistory = () => {
    const container = document.querySelector('#dirHistory');
    if (!container) return;
    let history = [];
    try { history = JSON.parse(localStorage.getItem(dirHistoryKey) || '[]'); } catch (_) { history = []; }
    container.innerHTML = history.slice(-6).reverse().map(dir => `<button class="dir-history-item" type="button" data-dir="${escape(dir)}">${escape(dir)}</button>`).join('');
    container.querySelectorAll('[data-dir]').forEach(button => button.addEventListener('click', () => {
      const input = document.querySelector('#uploadDir');
      if (input) { input.value = button.dataset.dir; input.dispatchEvent(new Event('input', { bubbles: true })); }
    }));
  };
  const addDirToHistory = dir => {
    if (!dir) return;
    let history = [];
    try { history = JSON.parse(localStorage.getItem(dirHistoryKey) || '[]'); } catch (_) { history = []; }
    history = history.filter(item => item !== dir);
    history.push(dir);
    localStorage.setItem(dirHistoryKey, JSON.stringify(history.slice(-20)));
    loadDirHistory();
  };
  const updateUploadLocationHint = () => {
    const input = document.querySelector('#uploadDir');
    const dir = sanitizeDirPath(input?.value.trim() || '');
    if (mode === 'server') { setHint(`实际保存位置：面板服务器 /uploads/${dir}`); return; }
    if (mode === 'oss') { setHint(`OSS 上传需要先配置直传参数，当前仅支持面板与主机通道。`); return; }
    setHint(`实际保存位置：当前主机 ${dir || '/'}（通过 Go 文件通道发送）`);
  };
  picker.addEventListener('change', () => { files = [...picker.files]; render(); });
  clear.addEventListener('click', () => { files = []; picker.value = ''; render(); });
  // server/oss 按钮在模板中带 disabled，点击事件永远不会触发；恢复可点击，
  // 点击时给出「目标未配置」的可见提示，上传通道保持当前 SSH 主机。
  const UNCONFIGURED_MODE_HINTS = {
    server: '面板服务器存储未开放：该上传目标尚未配置，文件仍将发送到当前 SSH 主机。',
    oss: 'OSS 直传尚未配置：该上传目标暂不可用，文件仍将发送到当前 SSH 主机。'
  };
  document.querySelectorAll('[data-mode]').forEach(button => {
    const target = button.dataset.mode || 'server';
    if (target !== 'remote') button.disabled = false;
    button.addEventListener('click', () => {
      if (target !== 'remote') {
        mode = 'remote';
        document.querySelectorAll('[data-mode]').forEach(item => item.classList.toggle('active', item.dataset.mode === 'remote'));
        setHint(UNCONFIGURED_MODE_HINTS[target] || '该上传目标尚未配置。');
        return;
      }
      mode = 'remote';
      document.querySelectorAll('[data-mode]').forEach(item => item.classList.toggle('active', item === button));
      updateUploadLocationHint();
    });
  });
  document.querySelectorAll('[data-mode]').forEach(item => item.classList.toggle('active', item.dataset.mode === mode));
  document.querySelector('#uploadDir')?.addEventListener('input', updateUploadLocationHint);
  document.querySelector('#uploadDir')?.addEventListener('keydown', event => { if (event.key === 'Enter') { event.preventDefault(); addDirToHistory(sanitizeDirPath(event.currentTarget.value.trim())); } });
  renderDirPresets();
  loadDirHistory();
  updateUploadLocationHint();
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
    if (mode !== 'remote') { setHint('该上传目标尚未配置；请选择当前主机。'); return; }
    const hostID = selectedHost();
    if (!hostID || files.length === 0) { setHint('请先选择当前服务器和文件。'); return; }
    const directory = document.querySelector('#uploadDir')?.value.trim() || '';
    upload.disabled = true;
    const progress = document.querySelector('#uploadProgress');
    if (progress) progress.hidden = false;
    let currentName = '';
    try {
      await connect();
      const totalBytes = files.reduce((total, file) => total + file.size, 0);
      let sentBytes = 0;
      for (const file of files) {
        currentName = file.name;
        const cleanedDir = directory.replace(/[\\/]+$/, '');
        const target = cleanedDir ? `${cleanedDir}/${file.name}` : file.name;
        const begun = await request({ action: 'upload.begin', path: target, size: file.size, offset: 0 });
        if (!begun.success) throw new Error('无法创建上传会话');
        for (let offset = 0, sequence = 0; offset < file.size; offset += chunkBytes, sequence += 1) {
          const part = new Uint8Array(await file.slice(offset, offset + chunkBytes).arrayBuffer());
          let raw = ''; for (const byte of part) raw += String.fromCharCode(byte);
          const acknowledged = await request({ action: 'upload.chunk', path: target, offset, sequence, data: btoa(raw) });
          if (!acknowledged.success || acknowledged.sequence !== sequence) throw new Error('上传分块未确认');
          const percent = totalBytes > 0 ? Math.round((sentBytes + offset + part.length) * 100 / totalBytes) : 100;
          const fill = document.querySelector('#progressFill');
          const text = document.querySelector('#progressText');
          if (fill) fill.style.width = `${percent}%`;
          if (text) text.textContent = `${percent}%`;
          await new Promise(requestAnimationFrame);
        }
        const finalized = await request({ action: 'upload.finalize', path: target });
        if (!finalized.success || !finalized.checksum) throw new Error('上传校验未通过');
        sentBytes += file.size;
      }
      addDirToHistory(sanitizeDirPath(directory));
      setHint(`已完成 ${files.length} 个文件，数据通过 Go 文件通道发送。`);
    } catch (error) {
      setHint(`${currentName ? `${currentName} 上传失败：` : ''}${error.message || '上传失败'}`);
    } finally {
      socket?.close(); socket = undefined; upload.disabled = files.length === 0;
      if (progress) window.setTimeout(() => { progress.hidden = true; const fill = document.querySelector('#progressFill'); const text = document.querySelector('#progressText'); if (fill) fill.style.width = '0%'; if (text) text.textContent = '0%'; }, 2000);
    }
  });
})();
