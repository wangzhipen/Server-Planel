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

function createFileSelectionSet(values = []) {
  const selected = new Set(values);
  const normalize = value => String(value || '').includes('/') ? String(value) : [FileManagerState.directory, value].filter(Boolean).join('/');
  const add = selected.add.bind(selected); const has = selected.has.bind(selected); const remove = selected.delete.bind(selected);
  selected.add = value => add(normalize(value));
  selected.has = value => has(normalize(value));
  selected.delete = value => remove(normalize(value));
  return selected;
}
const FileManagerState = { search: '', sort: 'modified-desc', selected: new Set(), directory: '', error: '' };

function syncFileManagerDirectory(dir) {
  const nextDirectory = sanitizeDirPath(dir || '');
  if (FileManagerState.directory !== nextDirectory) FileManagerState.selected.clear();
  FileManagerState.directory = nextDirectory;
}

function getFileKind(file) {
  if (file.isLink) return '符号链接';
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

function filePathForDir(dir, file) { return [sanitizeDirPath(dir || ''), file.name].filter(Boolean).join('/'); }
function filePath(file) { return filePathForDir(AppState.fileListDir, file); }
function fileSelectionKey(file, dir = AppState.fileListDir) { return filePathForDir(dir, file); }

function updateFileSelectionActions(files) {
  const selected = files.filter(file => FileManagerState.selected.has(fileSelectionKey(file)));
  const actions = $('#fileSelectionActions');
  if (!actions) return;
  actions.hidden = selected.length === 0;
  $('#fileSelectionCount').textContent = `已选 ${selected.length} 项`;
}

function renderFileBrowser(files) {
  const el = $('#fileBrowser');
  if (!el) return;
  FileManagerState.selected = createFileSelectionSet([...FileManagerState.selected].filter(key => files.some(file => fileSelectionKey(file) === key)));
  const visible = fileManagerVisibleFiles(files || []);
  if (!visible.length) {
    const hasSearch = Boolean(FileManagerState.search);
    const error = FileManagerState.error;
    el.innerHTML = `<div class="file-empty-state ${error ? 'file-error-state' : ''}"><div><strong>${error ? '文件列表加载失败' : hasSearch ? '未找到匹配文件' : '当前目录为空'}</strong><small>${error ? escapeHtml(error) : hasSearch ? '调整搜索条件，或清空搜索后重试。' : '可前往上传页添加文件，或切换目录。'}</small>${error ? '<button class="btn btn-secondary btn-sm" id="btnRetryFiles">重新加载</button>' : ''}</div></div>`;
    $('#btnRetryFiles')?.addEventListener('click', () => loadFileList(AppState.fileListDir));
    updateFileSelectionActions(files || []);
    return;
  }
  const rows = visible.map(file => {
    const iconName = file.isLink ? 'link' : file.isDir ? 'folder' : getFileIconName(file.name);
    const name = file.isLink
      ? `<span class="file-link-disabled" title="为避免路径越界，符号链接不支持在线操作">${escapeHtml(file.name)}</span>`
      : `<button class="file-path-link" data-action="${file.isDir ? 'open-dir' : 'preview'}" data-name="${escapeHtml(file.name)}" title="${file.isDir ? '打开目录' : '预览文件'}">${escapeHtml(file.name)}</button>`;
    const actions = file.isLink
      ? '<span class="file-action-unavailable">受保护</span>'
      : `${file.isDir ? '' : fileActionButton('download', file, 'download', '下载')}${fileActionButton('rename', file, 'edit', '重命名')}${fileActionButton('move', file, 'move', '移动')}${fileActionButton('delete', file, 'trash', '删除', true)}`;
    const selectionKey = fileSelectionKey(file);
    return `<tr><td><input type="checkbox" data-file-select="${escapeHtml(selectionKey)}" ${FileManagerState.selected.has(selectionKey) ? 'checked' : ''} aria-label="选择 ${escapeHtml(file.name)}"></td><td class="file-name-cell">${uiIcon(iconName)} ${name}</td><td class="file-kind">${escapeHtml(getFileKind(file))}</td><td>${file.isDir ? '--' : formatSize(file.size)}</td><td>${escapeHtml(formatTime(file.modified))}</td><td class="file-permission">${escapeHtml(file.permissions || '--')}</td><td class="file-owner">${escapeHtml(file.owner || '--')}</td><td><div class="file-actions">${actions}</div></td></tr>`;
  }).join('');
  el.innerHTML = `<table class="file-table"><thead><tr><th><input type="checkbox" id="fileSelectAll" aria-label="选择当前列表"></th><th>名称</th><th>类型</th><th>大小</th><th>修改时间</th><th>权限</th><th>UID:GID</th><th>操作</th></tr></thead><tbody>${rows}</tbody></table>`;
  $('#fileSelectAll').addEventListener('change', event => { visible.forEach(file => event.target.checked ? FileManagerState.selected.add(fileSelectionKey(file)) : FileManagerState.selected.delete(fileSelectionKey(file))); renderFileBrowser(files); });
  el.querySelectorAll('[data-file-select]').forEach(input => input.addEventListener('change', event => { event.target.checked ? FileManagerState.selected.add(event.target.dataset.fileSelect) : FileManagerState.selected.delete(event.target.dataset.fileSelect); updateFileSelectionActions(files); }));
  el.querySelectorAll('[data-action]').forEach(button => button.addEventListener('click', () => handleFileAction(button.dataset.action, files.find(file => file.name === button.dataset.name))));
  updateFileSelectionActions(files);
}

function handleFileAction(action, file) {
  if (!file) return;
  const sourceDir = AppState.fileListDir;
  const sourcePath = filePathForDir(sourceDir, file);
  if (action === 'open-dir') return loadFileList(filePath(file));
  if (action === 'preview') return openPreview(file.name, sourceDir);
  if (action === 'download') return downloadFile(sourcePath, file.name);
  if (action === 'rename') return showModal({ title: '重命名文件', message: `修改“${file.name}”的名称。`, type: 'input', inputValue: file.name, onConfirm: async name => { await http.patch('/api/files/rename', { path: sourcePath, name }); await loadFileList(AppState.fileListDir); } });
  if (action === 'move') return showModal({ title: '移动文件', message: `输入“${file.name}”的目标目录。移动后原路径将失效。`, type: 'input', inputValue: sourceDir, onConfirm: targetDir => showModal({ title: '确认移动', message: `确认将“${file.name}”移动到“${targetDir || '上传根目录'}”？`, type: 'danger', onConfirm: async () => { await http.patch('/api/files/move', { path: sourcePath, targetDir: sanitizeDirPath(targetDir) }); await loadFileList(AppState.fileListDir); } }) });
  if (action === 'delete') return showModal({ title: '删除文件', message: `即将永久删除“${file.name}”。此操作无法撤销。`, type: 'danger', onConfirm: async () => { await http.delete('/api/files', { path: sourcePath }); FileManagerState.selected.delete(file.name); showToast('已删除 1 项', 'success'); await loadFileList(AppState.fileListDir); } });
}

function fileActionButton(action, file, iconName, label, danger = false) {
  return `<button class="btn btn-secondary btn-sm file-action${danger ? ' file-action-danger' : ''}" data-action="${action}" data-name="${escapeHtml(file.name)}" title="${label} ${escapeHtml(file.name)}">${uiIcon(iconName)}<span>${label}</span></button>`;
}

async function runBatchFileOperation(files, operation, successLabel, sourceDir = AppState.fileListDir) {
  const successes = []; const failures = [];
  for (const file of files) {
    try { await operation(file, filePathForDir(sourceDir, file)); successes.push(file); }
    catch (error) { failures.push({ file, error }); }
  }
  FileManagerState.selected = new Set(failures.map(item => item.file.name));
  await loadFileList(AppState.fileListDir);
  if (failures.length) {
    const detail = failures.slice(0, 2).map(item => `${item.file.name}：${item.error?.message || '失败'}`).join('；');
    showToast(`${successLabel} ${successes.length} 项，失败 ${failures.length} 项${detail ? `（${detail}）` : ''}`, 'error');
  } else showToast(`${successLabel} ${successes.length} 项`, 'success');
  return { successes, failures };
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
  $('#btnDownloadSelected').addEventListener('click', () => AppState.fileList.filter(file => FileManagerState.selected.has(fileSelectionKey(file)) && !file.isDir).forEach(file => downloadFile(filePath(file), file.name)));
  $('#btnMoveSelected').addEventListener('click', () => { const selected = AppState.fileList.filter(file => FileManagerState.selected.has(file.name)); if (!selected.length) return; const sourceDir = AppState.fileListDir; showModal({ title: '批量移动文件', message: `输入 ${selected.length} 项的目标目录。`, type: 'input', inputValue: sourceDir, onConfirm: targetDir => { const safeTargetDir = sanitizeDirPath(targetDir); showModal({ title: '确认批量移动', message: `确认将 ${selected.length} 项移动到“${safeTargetDir || '上传根目录'}”？`, type: 'danger', onConfirm: () => runBatchFileOperation(selected, async (file, sourcePath) => http.patch('/api/files/move', { path: sourcePath, targetDir: safeTargetDir }), '已移动', sourceDir) }); } }); });
  $('#btnDeleteSelected').addEventListener('click', () => { const selected = AppState.fileList.filter(file => FileManagerState.selected.has(file.name)); if (!selected.length) return; const sourceDir = AppState.fileListDir; showModal({ title: '批量删除文件', message: `即将永久删除 ${selected.length} 项：${selected.slice(0, 3).map(file => file.name).join('、')}${selected.length > 3 ? ' 等' : ''}。此操作无法撤销。`, type: 'danger', onConfirm: () => runBatchFileOperation(selected, (file, sourcePath) => http.delete('/api/files', { path: sourcePath }), '已删除', sourceDir) }); });
}

async function downloadFile(path, filename) {
  try {
    const blob = await http.blob(`/api/files/download?path=${encodeURIComponent(path)}`);
    const link = document.createElement('a'); link.href = URL.createObjectURL(blob); link.download = filename; link.click(); URL.revokeObjectURL(link.href);
  } catch (error) { showToast(error.message, 'error'); }
}

function getFileIconName(filename) {
  const ext = getFileExt(filename);
  const map = {
    jpg: 'image', jpeg: 'image', png: 'image', gif: 'image', webp: 'image', svg: 'image', bmp: 'image',
    mp4: 'image', avi: 'image', mkv: 'image', mov: 'image', webm: 'image',
    zip: 'package', rar: 'package', '7z': 'package', tar: 'package', gz: 'package',
    sh: 'terminal', bat: 'terminal', exe: 'settings',
  };
  return map[ext] || 'file';
}

function getFileIcon(filename) { return uiIcon(getFileIconName(filename)); }
