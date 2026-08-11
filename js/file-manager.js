/**
 * 已上传文件浏览
 */

async function loadFileList(dir = '') {
  try {
    const url = '/api/files' + (dir ? `?dir=${encodeURIComponent(dir)}` : '');
    const data = await http.get(url);
    syncFileManagerDirectory(data.dir || dir);
    FileManagerState.error = '';
    AppState.fileList = data.files || [];
    AppState.fileListDir = data.dir || dir;
    renderFilePath(AppState.fileListDir);
    renderFileBrowser(AppState.fileList);
  } catch (e) {
    FileManagerState.error = e.message || '文件列表加载失败';
    renderFileBrowser([]);
    if (AppState.isAuthenticated) showToast('文件列表加载失败', 'error');
  }
}

const FileManagerState = { search: '', sort: 'modified-desc', selected: new Set(), directory: '', error: '' };

function syncFileManagerDirectory(dir) {
  const nextDirectory = sanitizeDirPath(dir || '');
  if (FileManagerState.directory !== nextDirectory) FileManagerState.selected.clear();
  FileManagerState.directory = nextDirectory;
}

function getFileKind(file) {
  if (file.isDir) return '目录';
  const extension = getFileExt(file.name);
  return extension ? extension.toUpperCase() : '文件';
}

function fileManagerVisibleFiles(files) {
  const keyword = FileManagerState.search.trim().toLowerCase();
  const list = files.filter(file => !keyword || String(file.name || '').toLowerCase().includes(keyword));
  return list.sort((left, right) => {
    if (left.isDir !== right.isDir) return left.isDir ? -1 : 1;
    if (FileManagerState.sort === 'name-asc') return String(left.name).localeCompare(String(right.name), 'zh-CN');
    if (FileManagerState.sort === 'size-desc') return Number(right.size || 0) - Number(left.size || 0);
    return new Date(right.modified || 0) - new Date(left.modified || 0);
  });
}

function filePath(file) { return [AppState.fileListDir, file.name].filter(Boolean).join('/'); }

function updateFileSelectionActions(files) {
  const selected = files.filter(file => FileManagerState.selected.has(file.name));
  const actions = $('#fileSelectionActions');
  if (!actions) return;
  actions.hidden = selected.length === 0;
  $('#fileSelectionCount').textContent = `已选 ${selected.length} 项`;
}

function renderFileBrowser(files) {
  const el = $('#fileBrowser');
  if (!el) return;
  FileManagerState.selected = new Set([...FileManagerState.selected].filter(name => files.some(file => file.name === name)));
  const visible = fileManagerVisibleFiles(files || []);
  if (!visible.length) {
    const hasSearch = Boolean(FileManagerState.search);
    const error = FileManagerState.error;
    el.innerHTML = `<div class="file-empty-state ${error ? 'file-error-state' : ''}"><div><strong>${error ? '文件列表加载失败' : hasSearch ? '未找到匹配文件' : '当前目录为空'}</strong><small>${error ? escapeHtml(error) : hasSearch ? '调整搜索条件，或清空搜索后重试。' : '可前往上传页添加文件，或切换目录。'}</small>${error ? '<button class="btn btn-secondary btn-sm" id="btnRetryFiles">重新加载</button>' : ''}</div></div>`;
    $('#btnRetryFiles')?.addEventListener('click', () => loadFileList(AppState.fileListDir));
    updateFileSelectionActions(files || []);
    return;
  }
  el.innerHTML = `<table class="file-table"><thead><tr><th><input type="checkbox" id="fileSelectAll" aria-label="选择当前列表"></th><th>名称</th><th>类型</th><th>大小</th><th>修改时间</th><th>权限</th><th>属主</th><th>操作</th></tr></thead><tbody>${visible.map(file => `<tr><td><input type="checkbox" data-file-select="${escapeHtml(file.name)}" ${FileManagerState.selected.has(file.name) ? 'checked' : ''} aria-label="选择 ${escapeHtml(file.name)}"></td><td class="file-name-cell"><span class="file-type-icon"><i data-lucide="${file.isDir ? 'folder' : getFileIcon(file.name)}" aria-hidden="true"></i></span> <button class="file-path-link" data-action="${file.isDir ? 'open-dir' : 'preview'}" data-name="${escapeHtml(file.name)}" title="${file.isDir ? '打开目录' : '预览文件'}">${escapeHtml(file.name)}</button></td><td class="file-kind">${escapeHtml(getFileKind(file))}</td><td>${file.isDir ? '--' : formatSize(file.size)}</td><td>${escapeHtml(formatTime(file.modified))}</td><td class="file-permission">${escapeHtml(file.permissions || '--')}</td><td>${escapeHtml(file.owner || '--')}</td><td><div class="file-actions">${file.isDir ? '' : `<button class="btn btn-secondary btn-sm file-action" data-action="download" data-name="${escapeHtml(file.name)}" title="下载" aria-label="下载 ${escapeHtml(file.name)}"><i data-lucide="download" aria-hidden="true"></i></button>`}<button class="btn btn-secondary btn-sm file-action" data-action="rename" data-name="${escapeHtml(file.name)}" title="重命名" aria-label="重命名 ${escapeHtml(file.name)}"><i data-lucide="pencil" aria-hidden="true"></i></button><button class="btn btn-secondary btn-sm file-action" data-action="move" data-name="${escapeHtml(file.name)}" title="移动" aria-label="移动 ${escapeHtml(file.name)}"><i data-lucide="folder-input" aria-hidden="true"></i></button><button class="btn btn-secondary btn-sm file-action file-action-danger" data-action="delete" data-name="${escapeHtml(file.name)}" title="删除" aria-label="删除 ${escapeHtml(file.name)}"><i data-lucide="trash-2" aria-hidden="true"></i></button></div></td></tr>`).join('')}</tbody></table>`;
  $('#fileSelectAll').addEventListener('change', event => { visible.forEach(file => event.target.checked ? FileManagerState.selected.add(file.name) : FileManagerState.selected.delete(file.name)); renderFileBrowser(files); });
  el.querySelectorAll('[data-file-select]').forEach(input => input.addEventListener('change', event => { event.target.checked ? FileManagerState.selected.add(event.target.dataset.fileSelect) : FileManagerState.selected.delete(event.target.dataset.fileSelect); updateFileSelectionActions(files); }));
  el.querySelectorAll('[data-action]').forEach(button => button.addEventListener('click', () => handleFileAction(button.dataset.action, files.find(file => file.name === button.dataset.name))));
  updateFileSelectionActions(files);
}

function handleFileAction(action, file) {
  if (!file) return;
  if (action === 'open-dir') return loadFileList(filePath(file));
  if (action === 'preview') return openPreview(file.name, AppState.fileListDir);
  if (action === 'download') return downloadFile(filePath(file), file.name);
  if (action === 'rename') return showModal({ title: '重命名文件', message: `修改“${file.name}”的名称。`, type: 'input', inputValue: file.name, onConfirm: async name => { await http.patch('/api/files/rename', { path: filePath(file), name }); loadFileList(AppState.fileListDir); } });
  if (action === 'move') return showModal({ title: '移动文件', message: `输入“${file.name}”的目标目录。移动后原路径将失效。`, type: 'input', inputValue: AppState.fileListDir, onConfirm: targetDir => showModal({ title: '确认移动', message: `确认将“${file.name}”移动到“${targetDir || '上传根目录'}”？`, type: 'danger', onConfirm: async () => { await http.patch('/api/files/move', { path: filePath(file), targetDir: sanitizeDirPath(targetDir) }); loadFileList(AppState.fileListDir); } }) });
  if (action === 'delete') return showModal({ title: '删除文件', message: `即将永久删除“${file.name}”。此操作无法撤销。`, type: 'danger', onConfirm: async () => { await http.delete('/api/files', { path: filePath(file) }); FileManagerState.selected.delete(file.name); showToast('已删除 1 项', 'success'); loadFileList(AppState.fileListDir); } });
}

function renderFilePath(dir) {
  const pathEl = $('#filePath');
  if (!pathEl) return;
  const parts = sanitizeDirPath(dir).split('/').filter(Boolean);
  pathEl.innerHTML = `<button class="file-path-link" data-dir="">上传根目录</button>${parts.map((part, index) => ` <span>/</span> <button class="file-path-link" data-dir="${escapeHtml(parts.slice(0, index + 1).join('/'))}">${escapeHtml(part)}</button>`).join('')}`;
  pathEl.querySelectorAll('.file-path-link').forEach(button => button.addEventListener('click', () => loadFileList(button.dataset.dir)));
}

function initFileManager() {
  $('#btnRefreshFiles').addEventListener('click', () => loadFileList(AppState.fileListDir));
  $('#fileSearch').addEventListener('input', event => { FileManagerState.search = event.target.value; renderFileBrowser(AppState.fileList); });
  $('#fileSort').addEventListener('change', event => { FileManagerState.sort = event.target.value; renderFileBrowser(AppState.fileList); });
  $('#btnDownloadSelected').addEventListener('click', () => AppState.fileList.filter(file => FileManagerState.selected.has(file.name) && !file.isDir).forEach(file => downloadFile(filePath(file), file.name)));
  $('#btnDeleteSelected').addEventListener('click', () => { const selected = AppState.fileList.filter(file => FileManagerState.selected.has(file.name)); if (!selected.length) return; showModal({ title: '批量删除文件', message: `即将永久删除 ${selected.length} 项：${selected.slice(0, 3).map(file => file.name).join('、')}${selected.length > 3 ? ' 等' : ''}。此操作无法撤销。`, type: 'danger', onConfirm: async () => { for (const file of selected) await http.delete('/api/files', { path: filePath(file) }); FileManagerState.selected.clear(); showToast(`已删除 ${selected.length} 项`, 'success'); loadFileList(AppState.fileListDir); } }); });
}

async function downloadFile(path, filename) {
  try {
    const response = await fetch(getApiUrl(`/api/files/download?path=${encodeURIComponent(path)}`), { headers: { Authorization: `Bearer ${AppState.token}` } });
    if (!response.ok) throw new Error('下载失败');
    const link = document.createElement('a'); link.href = URL.createObjectURL(await response.blob()); link.download = filename; link.click(); URL.revokeObjectURL(link.href);
  } catch (error) { showToast(error.message, 'error'); }
}

function getFileIcon(filename) {
  const ext = getFileExt(filename);
  const map = {
    // 图片
    jpg: '🖼️', jpeg: '🖼️', png: '🖼️', gif: '🖼️', webp: '🖼️', svg: '🖼️', bmp: '🖼️',
    // 视频
    mp4: '🎬', avi: '🎬', mkv: '🎬', mov: '🎬', webm: '🎬',
    // 音频
    mp3: '🎵', wav: '🎵', flac: '🎵', aac: '🎵',
    // 文档
    pdf: '📕', doc: '📘', docx: '📘', xls: '📗', xlsx: '📗', ppt: '📙', pptx: '📙',
    txt: '📄', md: '📝',
    // 代码
    js: '💛', ts: '💙', py: '🐍', java: '☕', go: '🔵', html: '🌐', css: '🎨', json: '📋',
    // 压缩
    zip: '📦', rar: '📦', '7z': '📦', tar: '📦', gz: '📦',
    // 其他
    sh: '⚙️', bat: '⚙️', exe: '⚙️', sql: '🗃️',
  };
  const iconMap = {
    jpg: 'image', jpeg: 'image', png: 'image', gif: 'image', webp: 'image', svg: 'image', bmp: 'image',
    mp4: 'film', avi: 'film', mkv: 'film', mov: 'film', webm: 'film',
    mp3: 'audio-lines', wav: 'audio-lines', flac: 'audio-lines', aac: 'audio-lines',
    pdf: 'file-text', doc: 'file-text', docx: 'file-text', xls: 'sheet', xlsx: 'sheet', ppt: 'presentation', pptx: 'presentation',
    zip: 'archive', rar: 'archive', '7z': 'archive', tar: 'archive', gz: 'archive',
    sh: 'file-code-2', bat: 'file-code-2', exe: 'file-code-2', sql: 'database',
  };
  return iconMap[ext] || (['js', 'ts', 'py', 'java', 'go', 'html', 'css', 'json', 'md'].includes(ext) ? 'file-code-2' : 'file');
}
