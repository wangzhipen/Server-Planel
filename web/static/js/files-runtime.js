(() => {
  const root = document.querySelector('[data-v4-files]');
  if (!root) return;
  const status = root.querySelector('[data-files-status]');
  const pathInput = document.querySelector('[data-files-path]');
  const list = document.querySelector('[data-files-list]');
  const progress = document.querySelector('[data-files-progress]');
  const picker = document.querySelector('[data-files-picker]');
  let socket;
  let roots = [];
  let currentPath = '';
  let pendingDownload = null;

  const setStatus = (text, state = '') => { status.textContent = text; status.dataset.state = state; };
  const send = request => {
    if (socket?.readyState !== WebSocket.OPEN) { setStatus('\u4f1a\u8bdd\u672a\u8fde\u63a5', 'error'); return false; }
    socket.send(JSON.stringify({ type: 'file', request }));
    return true;
  };
  const parentPath = value => {
    const normalized = value.replace(/[\\/]+$/, '');
    const separator = normalized.includes('\\') ? '\\' : '/';
    const index = normalized.lastIndexOf(separator);
    if (index <= 0) return roots.includes(normalized) ? normalized : (roots[0] || normalized);
    const parent = normalized.slice(0, index);
    return /^[A-Za-z]:$/.test(parent) ? `${parent}\\` : parent;
  };
  const joinPath = (base, name) => `${base}${base.endsWith('\\') || base.endsWith('/') ? '' : (base.includes('\\') ? '\\' : '/')}${name}`;
  const formatSize = value => value < 1024 ? `${value} B` : value < 1048576 ? `${(value / 1024).toFixed(1)} KB` : `${(value / 1048576).toFixed(1)} MB`;
  const escapeHTML = value => String(value).replace(/[&<>"']/g, char => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[char]));
  const render = entries => {
    if (!entries.length) { list.innerHTML = '<tr><td class="empty" colspan="4">\u76ee\u5f55\u4e3a\u7a7a</td></tr>'; return; }
    list.innerHTML = entries.map(entry => `<tr><td><button class="name" data-file-open="${escapeHTML(entry.path)}" data-directory="${entry.directory}">${entry.directory ? '&#128193;' : '&#128196;'} ${escapeHTML(entry.name)}</button></td><td>${entry.directory ? '-' : formatSize(entry.size || 0)}</td><td>${escapeHTML(entry.modifiedAt || '-')}</td><td><div class="actions"><button class="btn" data-file-rename="${escapeHTML(entry.path)}">\u91cd\u547d\u540d</button><button class="btn" data-file-move="${escapeHTML(entry.path)}">\u79fb\u52a8</button>${entry.directory ? '' : `<button class="btn" data-file-download="${escapeHTML(entry.path)}" data-file-name="${escapeHTML(entry.name)}">\u4e0b\u8f7d</button>`}<button class="btn" data-file-delete="${escapeHTML(entry.path)}">\u5220\u9664</button></div></td></tr>`).join('');
  };
  const openPath = value => { currentPath = value; pathInput.value = value; setStatus('\u6b63\u5728\u52a0\u8f7d'); send({ action: 'list', path: value }); };
  const connect = () => {
    const endpoint = new URL(root.dataset.filesUrl, location.origin);
    endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    socket = new WebSocket(endpoint);
    socket.onopen = () => setStatus('\u6b63\u5728\u521d\u59cb\u5316');
    socket.onclose = () => setStatus('\u5df2\u65ad\u5f00', 'error');
    socket.onerror = () => setStatus('\u8fde\u63a5\u5931\u8d25', 'error');
    socket.onmessage = event => {
      const message = JSON.parse(event.data);
      if (message.type === 'opened') { setStatus('\u5df2\u8fde\u63a5'); send({ action: 'drives' }); return; }
      if (message.type === 'error') { setStatus(message.error || '\u64cd\u4f5c\u5931\u8d25', 'error'); return; }
      if (message.type !== 'data') return;
      const payload = message.payload;
      if (Array.isArray(payload) && payload.every(item => typeof item === 'string')) { roots = payload; if (roots[0]) openPath(roots[0]); return; }
      if (Array.isArray(payload)) { render(payload); setStatus('\u5df2\u8fde\u63a5'); return; }
      if (payload?.action === 'download.chunk' && pendingDownload) { const raw = atob(payload.data); const chunk = new Uint8Array(raw.length); for (let i=0;i<raw.length;i++) chunk[i]=raw.charCodeAt(i); pendingDownload.chunks.push(chunk); return; }
      if (payload?.action === 'download.finalize' && pendingDownload) { const link=document.createElement('a'); link.href=URL.createObjectURL(new Blob(pendingDownload.chunks)); link.download=pendingDownload.name; link.click(); URL.revokeObjectURL(link.href); pendingDownload=null; setStatus('\u4e0b\u8f7d\u5b8c\u6210'); return; }
      if (payload?.error) { setStatus(payload.error, 'error'); return; }
      if (payload?.directory !== undefined) { setStatus(`${payload.name || payload.path} / ${payload.directory ? '\u76ee\u5f55' : formatSize(payload.size || 0)}`); return; }
      if (payload?.success || payload?.path) openPath(currentPath);
    };
  };
  document.querySelector('[data-files-refresh]').onclick = () => openPath(currentPath);
  document.querySelector('[data-files-open]').onclick = () => openPath(pathInput.value.trim());
  document.querySelector('[data-files-up]').onclick = () => openPath(parentPath(currentPath));
  document.querySelector('[data-files-mkdir]').onclick = () => { const name=prompt('\u76ee\u5f55\u540d\u79f0'); if(name) send({action:'mkdir',path:joinPath(currentPath,name)}); };
  document.querySelector('[data-files-upload]').onclick = () => picker.click();
  picker.onchange = async () => {
    const file=picker.files[0]; if(!file)return; const bytes=new Uint8Array(await file.arrayBuffer()); const digest=Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',bytes))).map(v=>v.toString(16).padStart(2,'0')).join(''); const target=joinPath(currentPath,file.name); send({action:'upload.begin',path:target,size:file.size,offset:0});
    for(let offset=0,sequence=0;offset<bytes.length;offset+=65536,sequence++){const part=bytes.slice(offset,offset+65536);let raw='';for(let i=0;i<part.length;i++)raw+=String.fromCharCode(part[i]);send({action:'upload.chunk',offset,sequence,data:btoa(raw)});progress.value=Math.round((offset+part.length)*100/bytes.length);await new Promise(resolve=>setTimeout(resolve,0));}
    send({action:'upload.finalize',checksum:digest}); picker.value='';
  };
  list.onclick = event => {
    const open=event.target.closest('[data-file-open]'); if(open){if(open.dataset.directory==='true')openPath(open.dataset.fileOpen);else send({action:'stat',path:open.dataset.fileOpen});return;}
    const rename=event.target.closest('[data-file-rename]'); if(rename){const name=prompt('\u65b0\u540d\u79f0');if(name)send({action:'rename',path:rename.dataset.fileRename,target:joinPath(parentPath(rename.dataset.fileRename),name)});return;}
    const move=event.target.closest('[data-file-move]'); if(move){const target=prompt('\u76ee\u6807\u8def\u5f84',move.dataset.fileMove);if(target&&target!==move.dataset.fileMove)send({action:'move',path:move.dataset.fileMove,target});return;}
    const remove=event.target.closest('[data-file-delete]'); if(remove&&confirm('\u786e\u8ba4\u5220\u9664\uff1f'))send({action:'delete',path:remove.dataset.fileDelete});
    const download=event.target.closest('[data-file-download]'); if(download){pendingDownload={name:download.dataset.fileName,chunks:[]};send({action:'download',path:download.dataset.fileDownload,offset:0,length:65536,sequence:0});}
  };
  connect();
})();
