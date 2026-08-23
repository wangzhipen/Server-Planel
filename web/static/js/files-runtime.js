/**
 * V4 文件工作区 runtime。
 *
 * 视觉与交互对齐原版 Server Panel 文件面板（index.html #panel-files 与
 * js/file-manager.js）：.file-path-link 面包屑、8 列 .file-table、
 * .file-action 行内图标按钮、.file-empty-state 空态、搜索 / 排序 / 多选
 * 批量操作。
 *
 * 传输契约保持 V4 原样：通过 data-files-url 建立 WebSocket 文件会话
 * （Go Agent Tunnel purpose=file 或 Direct SFTP /ws/v4/files），动作词汇
 * list / drives / stat / mkdir / rename / move / delete / download /
 * upload.begin / upload.chunk / upload.finalize 不变。
 */
(() => {
  const root = document.querySelector('[data-v4-files]');
  if (!root) return;

  const status = root.querySelector('[data-files-status]');
  const breadcrumb = root.querySelector('[data-files-breadcrumb]');
  const searchInput = root.querySelector('[data-files-search]');
  const sortSelect = root.querySelector('[data-files-sort]');
  const selectionActions = root.querySelector('[data-files-selection-actions]');
  const selectionCount = root.querySelector('[data-files-selection-count]');
  const table = root.querySelector('[data-files-table]');
  const list = root.querySelector('[data-files-list]');
  const selectAll = root.querySelector('[data-files-select-all]');
  const emptyBox = root.querySelector('[data-files-empty]');
  const emptyState = emptyBox ? emptyBox.querySelector('.file-empty-state') : null;
  const emptyTitle = root.querySelector('[data-files-empty-title]');
  const emptyHint = root.querySelector('[data-files-empty-hint]');
  const retryButton = root.querySelector('[data-files-retry]');
  const pathInput = root.querySelector('[data-files-path]');
  const progress = root.querySelector('[data-files-progress]');
  const picker = root.querySelector('[data-files-picker]');

  let socket;
  let roots = [];
  let currentPath = '';
  let entries = [];
  let search = '';
  let sortMode = sortSelect ? sortSelect.value : 'modified-desc';
  const selected = new Set();
  let lastError = '';
  let pendingDownload = null;
  const downloadQueue = [];
  let pendingUpload = null;
  const uploadChunkBytes = 32 * 1024;
  const uploadRequestTimeout = 30_000;

  /* ---------- 基础工具 ---------- */

  const escapeHTML = value => String(value).replace(/[&<>"']/g, char => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[char]));
  const icon = name => (typeof globalThis.uiIcon === 'function' ? globalThis.uiIcon(name) : '');
  const setStatus = (text, state = '') => {
    if (!status) return;
    status.textContent = text;
    status.dataset.state = state;
  };
  const send = request => {
    if (socket?.readyState !== WebSocket.OPEN) { setStatus('会话未连接', 'error'); return false; }
    socket.send(JSON.stringify({ type: 'file', request }));
    return true;
  };
  const uploadRequest = request => new Promise((resolve, reject) => {
    if (pendingUpload) { reject(new Error('上传请求仍在处理中')); return; }
    const active = { resolve, reject, action: request.action, sequence: request.sequence, timer: undefined };
    active.timer = window.setTimeout(() => { if (pendingUpload === active) { pendingUpload = null; reject(new Error('Agent 文件操作超时')); } }, uploadRequestTimeout);
    pendingUpload = active;
    if (!send(request)) { finishUploadRequest()?.reject(new Error('会话未连接')); }
  });
  const finishUploadRequest = () => { const active = pendingUpload; pendingUpload = null; if (active) window.clearTimeout(active.timer); return active; };

  /* ---------- 路径处理（兼容 / 与 \ 两种主机） ---------- */

  const separatorOf = value => (String(value).includes('\\') ? '\\' : '/');
  const rootOf = value => {
    const drive = /^[A-Za-z]:/.exec(String(value));
    return drive ? `${drive[0]}\\` : '/';
  };
  const segmentsOf = value => {
    const normalized = String(value);
    const base = rootOf(normalized);
    const rest = normalized.startsWith(base) ? normalized.slice(base.length) : normalized.replace(/^[\\/]+/, '');
    return rest.split(separatorOf(normalized)).filter(Boolean);
  };
  const normalizeRoot = value => (/^[A-Za-z]:$/.test(value) ? `${value}\\` : value);
  const normalizeEntry = item => (item.path ? item : { ...item, path: joinPath(currentPath, item.name || '') });
  const parentPath = value => {
    const normalized = value.replace(/[\\/]+$/, '');
    const separator = normalized.includes('\\') ? '\\' : '/';
    const index = normalized.lastIndexOf(separator);
    if (index <= 0) return roots.includes(normalized) ? normalized : (roots[0] || normalized);
    const parent = normalized.slice(0, index);
    return /^[A-Za-z]:$/.test(parent) ? `${parent}\\` : parent;
  };
  const joinPath = (base, name) => `${base}${base.endsWith('\\') || base.endsWith('/') ? '' : (base.includes('\\') ? '\\' : '/')}${name}`;

  /* ---------- 格式化（对齐 js/utils.js 的 formatSize / formatTime） ---------- */

  const formatSize = value => {
    if (!value || value <= 0) return '0 B';
    if (value < 1024) return `${value} B`;
    if (value < 1048576) return `${(value / 1024).toFixed(1)} KB`;
    if (value < 1073741824) return `${(value / 1048576).toFixed(1)} MB`;
    return `${(value / 1073741824).toFixed(2)} GB`;
  };
  const formatTime = value => {
    if (!value) return '-';
    const date = new Date(value);
    if (Number.isNaN(date.getTime())) return String(value);
    const pad = part => String(part).padStart(2, '0');
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
  };
  const extensionOf = name => {
    const index = String(name).lastIndexOf('.');
    return index === -1 ? '' : String(name).slice(index + 1).toLowerCase();
  };
  const FILE_ICON_BY_EXTENSION = {
    jpg: 'image', jpeg: 'image', png: 'image', gif: 'image', webp: 'image', svg: 'image', bmp: 'image',
    mp4: 'image', avi: 'image', mkv: 'image', mov: 'image', webm: 'image',
    zip: 'package', rar: 'package', '7z': 'package', tar: 'package', gz: 'package',
    sh: 'terminal', bat: 'terminal', exe: 'settings',
  };
  const kindOf = entry => {
    if (entry.directory) return '目录';
    const extension = extensionOf(entry.name);
    return extension ? extension.toUpperCase() : '文件';
  };
  const iconOf = entry => (entry.directory ? 'folder' : (FILE_ICON_BY_EXTENSION[extensionOf(entry.name)] || 'file'));

  /* ---------- 列表管线：搜索 / 排序 / 多选 ---------- */

  const visibleEntries = () => {
    const keyword = search.trim().toLowerCase();
    const filtered = entries.filter(entry => !keyword || String(entry.name || '').toLowerCase().includes(keyword));
    return filtered.sort((left, right) => {
      if (left.directory !== right.directory) return left.directory ? -1 : 1;
      if (sortMode === 'name-asc') return String(left.name || '').localeCompare(String(right.name || ''), 'zh-CN');
      if (sortMode === 'size-desc') return Number(right.size || 0) - Number(left.size || 0);
      return new Date(right.modifiedAt || 0) - new Date(left.modifiedAt || 0);
    });
  };
  const pruneSelection = () => {
    for (const path of [...selected]) {
      if (!entries.some(entry => entry.path === path)) selected.delete(path);
    }
  };
  const updateSelectionActions = visible => {
    if (!selectionActions || !selectionCount) return;
    const count = (visible || visibleEntries()).filter(entry => selected.has(entry.path)).length;
    selectionActions.hidden = count === 0;
    selectionCount.textContent = `已选 ${count} 项`;
  };
  const selectedEntries = () => entries.filter(entry => selected.has(entry.path));

  /* ---------- 渲染 ---------- */

  const showEmptyState = (title, hint, { error = false, retry = false } = {}) => {
    if (table) table.hidden = true;
    if (emptyBox) emptyBox.hidden = false;
    if (emptyState) emptyState.classList.toggle('file-error-state', error);
    if (emptyTitle) emptyTitle.textContent = title;
    if (emptyHint) emptyHint.textContent = hint;
    if (retryButton) retryButton.hidden = !retry;
  };
  const showTable = () => {
    if (table) table.hidden = false;
    if (emptyBox) emptyBox.hidden = true;
  };

  const renderBreadcrumb = () => {
    if (!breadcrumb) return;
    if (!currentPath) { breadcrumb.textContent = '等待连接'; return; }
    const base = rootOf(currentPath);
    const separator = separatorOf(currentPath);
    const rootChoices = roots.length ? roots : [base];
    const crumbs = rootChoices.map(choice => `<button class="file-path-link" type="button" data-files-nav="${escapeHTML(choice)}">${escapeHTML(choice)}</button>`);
    let accumulator = base;
    const segmentCrumbs = [];
    for (const segment of segmentsOf(currentPath)) {
      accumulator = joinPath(accumulator, segment);
      segmentCrumbs.push(`<button class="file-path-link" type="button" data-files-nav="${escapeHTML(accumulator)}">${escapeHTML(segment)}</button>`);
    }
    const separatorMarkup = ` <span>${escapeHTML(separator)}</span> `;
    breadcrumb.innerHTML = crumbs.join(' ') + (segmentCrumbs.length ? separatorMarkup + segmentCrumbs.join(separatorMarkup) : '');
  };

  const renderRow = entry => {
    const path = escapeHTML(entry.path);
    const name = escapeHTML(entry.name || '');
    const nameMarkup = entry.directory
      ? `<button class="file-path-link" type="button" data-file-open="${path}" title="打开目录">${name}</button>`
      : name;
    // 操作列对齐原版 28px 图标按钮：按钮内只放 uiIcon 图标，文字说明走 title。
    const actions = [];
    if (!entry.directory) {
      actions.push(`<button class="btn btn-secondary btn-sm file-action" type="button" data-file-download="${path}" data-file-name="${name}" title="下载 ${name}" aria-label="下载 ${name}">${icon('download')}</button>`);
    }
    actions.push(`<button class="btn btn-secondary btn-sm file-action" type="button" data-file-rename="${path}" data-file-name="${name}" title="重命名 ${name}" aria-label="重命名 ${name}">${icon('edit')}</button>`);
    if (!entry.directory) actions.push(`<button class="btn btn-secondary btn-sm file-action" type="button" data-file-copy="${path}" data-file-name="${name}" title="复制 ${name}" aria-label="复制 ${name}">${icon('copy')}</button>`);
    actions.push(`<button class="btn btn-secondary btn-sm file-action" type="button" data-file-move="${path}" data-file-name="${name}" title="移动 ${name}" aria-label="移动 ${name}">${icon('move')}</button>`);
    actions.push(`<button class="btn btn-secondary btn-sm file-action file-action-danger" type="button" data-file-delete="${path}" data-file-name="${name}" title="删除 ${name}" aria-label="删除 ${name}">${icon('trash')}</button>`);
    return `<tr><td><input type="checkbox" data-file-select="${path}" ${selected.has(entry.path) ? 'checked' : ''} aria-label="选择 ${name}"></td><td class="file-name-cell">${icon(iconOf(entry))} ${nameMarkup}</td><td class="file-kind">${escapeHTML(kindOf(entry))}</td><td>${entry.directory ? '--' : escapeHTML(formatSize(entry.size || 0))}</td><td>${escapeHTML(formatTime(entry.modifiedAt))}</td><td class="file-permission">${escapeHTML(entry.permissions || '--')}</td><td class="file-owner">${escapeHTML(entry.owner || '--')}</td><td><div class="file-actions">${actions.join('')}</div></td></tr>`;
  };

  const render = () => {
    if (pathInput) pathInput.value = currentPath;
    renderBreadcrumb();
    pruneSelection();
    const visible = visibleEntries();
    if (!visible.length) {
      if (list) list.innerHTML = '';
      if (selectAll) selectAll.checked = false;
      if (lastError) showEmptyState('文件列表加载失败', lastError, { error: true, retry: true });
      else if (search.trim()) showEmptyState('未找到匹配文件', '调整搜索条件，或清空搜索后重试。');
      else showEmptyState('当前目录为空', '可前往上传页添加文件，或切换目录。');
      updateSelectionActions(visible);
      return;
    }
    showTable();
    if (list) list.innerHTML = visible.map(renderRow).join('');
    if (selectAll) selectAll.checked = visible.every(entry => selected.has(entry.path));
    updateSelectionActions(visible);
  };

  const openPath = value => {
    currentPath = value;
    if (pathInput) pathInput.value = value;
    selected.clear();
    lastError = '';
    renderBreadcrumb();
    showEmptyState('正在加载', '正在读取目录内容。');
    setStatus('正在加载');
    send({ action: 'list', path: value });
  };

  /* ---------- 下载队列（WS 单会话串行） ---------- */

  const pumpDownload = () => {
    if (pendingDownload || !downloadQueue.length) return;
    const next = downloadQueue.shift();
    pendingDownload = { name: next.name, chunks: [] };
    send({ action: 'download', path: next.path, offset: 0, length: 65536, sequence: 0 });
  };
  const startDownload = (path, name) => {
    downloadQueue.push({ path, name });
    pumpDownload();
  };

  /* ---------- WebSocket 文件会话 ---------- */

  const connect = () => {
    const endpoint = new URL(root.dataset.filesUrl, location.origin);
    endpoint.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    socket = new WebSocket(endpoint);
    socket.onopen = () => setStatus('正在初始化');
    socket.onclose = () => {
      finishUploadRequest()?.reject(new Error('会话已断开'));
      pendingDownload = null;
      downloadQueue.length = 0;
      setStatus('已断开', 'error');
    };
    socket.onerror = () => setStatus('连接失败', 'error');
    socket.onmessage = event => {
      const message = JSON.parse(event.data);
      if (message.type === 'opened') { setStatus('正在初始化'); send({ action: 'drives' }); return; }
      if (message.type === 'error') {
        finishUploadRequest()?.reject(new Error(message.error || '操作失败'));
        pendingDownload = null;
        lastError = message.error || '操作失败';
        setStatus(lastError, 'error');
        render();
        return;
      }
      if (message.type !== 'data') return;
      const payload = message.payload;
      if (Array.isArray(payload) && payload.length && payload.every(item => typeof item === 'string')) {
        roots = payload.map(normalizeRoot);
        if (roots[0]) openPath(roots[0]);
        return;
      }
      if (Array.isArray(payload)) {
        entries = payload.map(normalizeEntry);
        lastError = '';
        render();
        setStatus('已连接');
        return;
      }
      if (payload?.action === 'download.chunk' && pendingDownload) {
        const raw = atob(payload.data);
        const chunk = new Uint8Array(raw.length);
        for (let i = 0; i < raw.length; i++) chunk[i] = raw.charCodeAt(i);
        pendingDownload.chunks.push(chunk);
        return;
      }
      if (payload?.action === 'download.finalize' && pendingDownload) {
        const link = document.createElement('a');
        link.href = URL.createObjectURL(new Blob(pendingDownload.chunks));
        link.download = pendingDownload.name;
        link.click();
        URL.revokeObjectURL(link.href);
        pendingDownload = null;
        setStatus('下载完成');
        pumpDownload();
        return;
      }
      if (payload?.error) {
        finishUploadRequest()?.reject(new Error(payload.error));
        lastError = payload.error;
        setStatus(payload.error, 'error');
        render();
        return;
      }
      if (pendingUpload && payload?.action === pendingUpload.action && (pendingUpload.sequence === undefined || payload.sequence === pendingUpload.sequence)) { finishUploadRequest()?.resolve(payload); return; }
      if (payload?.directory !== undefined) { setStatus(`${payload.name || payload.path} / ${payload.directory ? '目录' : formatSize(payload.size || 0)}`); return; }
      if (payload?.success || payload?.path) openPath(currentPath);
    };
  };

  /* ---------- 事件绑定 ---------- */

  const refreshButton = root.querySelector('[data-files-refresh]');
  if (refreshButton) refreshButton.onclick = () => openPath(currentPath);
  const upButton = root.querySelector('[data-files-up]');
  if (upButton) upButton.onclick = () => { if (currentPath) openPath(parentPath(currentPath)); };
  const mkdirButton = root.querySelector('[data-files-mkdir]');
  if (mkdirButton) mkdirButton.onclick = () => {
    const name = prompt('目录名称');
    if (name) send({ action: 'mkdir', path: joinPath(currentPath, name) });
  };
  if (retryButton) retryButton.onclick = () => openPath(currentPath);
  if (searchInput) searchInput.addEventListener('input', () => { search = searchInput.value; render(); });
  if (sortSelect) sortSelect.addEventListener('change', () => { sortMode = sortSelect.value; render(); });
  breadcrumb?.addEventListener('click', event => {
    const link = event.target.closest('[data-files-nav]');
    if (link) openPath(link.dataset.filesNav);
  });
  selectAll?.addEventListener('change', event => {
    visibleEntries().forEach(entry => {
      if (event.target.checked) selected.add(entry.path);
      else selected.delete(entry.path);
    });
    render();
  });
  list?.addEventListener('change', event => {
    const checkbox = event.target.closest('[data-file-select]');
    if (!checkbox) return;
    if (checkbox.checked) selected.add(checkbox.dataset.fileSelect);
    else selected.delete(checkbox.dataset.fileSelect);
    const visible = visibleEntries();
    updateSelectionActions(visible);
    if (selectAll) selectAll.checked = visible.length > 0 && visible.every(entry => selected.has(entry.path));
  });
  list?.addEventListener('click', event => {
    const open = event.target.closest('[data-file-open]');
    if (open) { openPath(open.dataset.fileOpen); return; }
    const rename = event.target.closest('[data-file-rename]');
    if (rename) {
      const name = prompt('新名称', rename.dataset.fileName);
      if (name && name !== rename.dataset.fileName) send({ action: 'rename', path: rename.dataset.fileRename, target: joinPath(parentPath(rename.dataset.fileRename), name) });
      return;
    }
    const move = event.target.closest('[data-file-move]');
    if (move) {
      const targetDir = prompt('目标目录', currentPath);
      if (targetDir && targetDir.trim()) send({ action: 'move', path: move.dataset.fileMove, target: joinPath(targetDir.trim(), move.dataset.fileName) });
      return;
    }
    const copy = event.target.closest('[data-file-copy]');
    if (copy) {
      const targetDir = prompt('复制到目标目录', currentPath);
      if (targetDir && targetDir.trim()) send({ action: 'copy', path: copy.dataset.fileCopy, target: joinPath(targetDir.trim(), copy.dataset.fileName) });
      return;
    }
    const remove = event.target.closest('[data-file-delete]');
    if (remove) {
      if (confirm(`确认删除“${remove.dataset.fileName}”？`)) send({ action: 'delete', path: remove.dataset.fileDelete });
      return;
    }
    const download = event.target.closest('[data-file-download]');
    if (download) startDownload(download.dataset.fileDownload, download.dataset.fileName);
  });
  const downloadSelectedButton = root.querySelector('[data-files-download-selected]');
  if (downloadSelectedButton) downloadSelectedButton.onclick = () => {
    selectedEntries().filter(entry => !entry.directory).forEach(entry => startDownload(entry.path, entry.name));
  };
  const moveSelectedButton = root.querySelector('[data-files-move-selected]');
  if (moveSelectedButton) moveSelectedButton.onclick = () => {
    const items = selectedEntries();
    if (!items.length) return;
    const targetDir = prompt(`输入 ${items.length} 项的目标目录`, currentPath);
    if (!targetDir || !targetDir.trim()) return;
    items.forEach(entry => send({ action: 'move', path: entry.path, target: joinPath(targetDir.trim(), entry.name) }));
  };
  const copySelectedButton = root.querySelector('[data-files-copy-selected]');
  if (copySelectedButton) copySelectedButton.onclick = () => {
    const items = selectedEntries().filter(entry => !entry.directory);
    if (!items.length) return;
    const targetDir = prompt(`复制 ${items.length} 项到目标目录`, currentPath);
    if (!targetDir || !targetDir.trim()) return;
    items.forEach(entry => send({ action: 'copy', path: entry.path, target: joinPath(targetDir.trim(), entry.name) }));
  };
  const deleteSelectedButton = root.querySelector('[data-files-delete-selected]');
  if (deleteSelectedButton) deleteSelectedButton.onclick = () => {
    const items = selectedEntries();
    if (!items.length) return;
    if (!confirm(`确认删除已选的 ${items.length} 项？`)) return;
    items.forEach(entry => send({ action: 'delete', path: entry.path }));
  };

  // 上传通道保持 V4 会话契约（upload.begin / upload.chunk / upload.finalize）。
  // 原版文件面板没有上传入口（上传在 /transfers 页），因此选择器保持隐藏，
  // 只保留会话能力，不在本页渲染上传按钮。
  if (picker) picker.onchange = async () => {
    const file = picker.files[0];
    if (!file) return;
    try {
      const target = joinPath(currentPath, file.name);
      const begun = await uploadRequest({ action: 'upload.begin', path: target, size: file.size, offset: 0 });
      if (!begun.success) throw new Error('无法创建上传会话');
      for (let offset = 0, sequence = 0; offset < file.size; offset += uploadChunkBytes, sequence++) {
        const part = new Uint8Array(await file.slice(offset, offset + uploadChunkBytes).arrayBuffer());
        let raw = '';
        for (let i = 0; i < part.length; i++) raw += String.fromCharCode(part[i]);
        const acknowledged = await uploadRequest({ action: 'upload.chunk', offset, sequence, data: btoa(raw) });
        if (!acknowledged.success || acknowledged.sequence !== sequence) throw new Error('上传分块未确认');
        if (progress) progress.value = Math.round((offset + part.length) * 100 / file.size);
      }
      const finalized = await uploadRequest({ action: 'upload.finalize' });
      if (!finalized.success || !finalized.checksum) throw new Error('上传校验未通过');
      setStatus('上传完成');
      openPath(currentPath);
    } catch (error) {
      setStatus(error.message || '上传失败', 'error');
    } finally {
      picker.value = '';
    }
  };

  connect();
})();
