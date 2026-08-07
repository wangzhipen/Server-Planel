/**
 * 已上传文件浏览
 */

async function loadFileList(dir = '') {
  try {
    const url = '/api/files' + (dir ? `?dir=${encodeURIComponent(dir)}` : '');
    const data = await http.get(url);
    AppState.fileList = data.files || [];
    AppState.fileListDir = data.dir || dir;
    renderFilePath(AppState.fileListDir);
    renderFileBrowser(AppState.fileList);
  } catch (e) {
    renderFileBrowser([]);
    if (AppState.isAuthenticated) showToast('文件列表加载失败', 'error');
  }
}

function renderFileBrowser(files) {
  const el = $('#fileBrowser');
  if (!el) return;

  if (!files || files.length === 0) {
    el.innerHTML = '<p class="empty-hint">📭 暂无文件，请先上传</p>';
    return;
  }

  el.innerHTML = files.map((f, index) => {
    const icon = f.isDir ? '📁' : getFileIcon(f.name);
    const size = f.isDir ? '-' : formatSize(f.size);
    const time = formatTime(f.modified);
    return `
      <div class="file-item-row" data-name="${escapeHtml(f.name)}" data-dir="${f.isDir}">
        <span class="icon">${icon}</span>
        <span class="name">${escapeHtml(f.name)}</span>
        <span class="time">${time}</span>
        <span class="size">${size}</span>
        ${f.isDir ? `<button class="btn btn-sm btn-secondary file-preview-btn" data-action="open-dir" data-index="${index}">打开</button>` : `<button class="btn btn-sm btn-secondary file-preview-btn" data-action="preview" data-index="${index}">预览</button><button class="btn btn-sm btn-secondary file-preview-btn" data-action="download" data-index="${index}">下载</button>`}
        <button class="btn btn-sm btn-secondary file-preview-btn" data-action="rename" data-index="${index}">改名</button><button class="btn btn-sm btn-danger file-preview-btn" data-action="delete" data-index="${index}">删除</button>
      </div>
    `;
  }).join('');

  el.querySelectorAll('[data-action]').forEach(button => {
    button.addEventListener('click', () => {
      const file = files[Number(button.dataset.index)];
      if (!file) return;
      if (button.dataset.action === 'open-dir') {
        loadFileList([AppState.fileListDir, file.name].filter(Boolean).join('/'));
      } else if (button.dataset.action === 'preview') {
        openPreview(file.name, AppState.fileListDir);
      }
      if (button.dataset.action === 'download') downloadFile([AppState.fileListDir, file.name].filter(Boolean).join('/'), file.name);
      if (button.dataset.action === 'rename') showModal({ title: '重命名文件', message: '请输入新名称', type: 'input', inputValue: file.name, onConfirm: async name => { await http.patch('/api/files/rename', { path: [AppState.fileListDir, file.name].filter(Boolean).join('/'), name }); loadFileList(AppState.fileListDir); } });
      if (button.dataset.action === 'delete') showModal({ title: '删除文件', message: `确定删除 ${file.name} 吗？此操作无法撤销。`, type: 'danger', onConfirm: async () => { await http.delete('/api/files', { path: [AppState.fileListDir, file.name].filter(Boolean).join('/') }); showToast('已删除', 'success'); loadFileList(AppState.fileListDir); } });
    });
  });
}

function renderFilePath(dir) {
  const pathEl = $('#filePath');
  if (!pathEl) return;
  const parts = sanitizeDirPath(dir).split('/').filter(Boolean);
  pathEl.innerHTML = `<button class="file-path-link" data-dir="">上传根目录</button>${parts.map((part, index) => ` <span>/</span> <button class="file-path-link" data-dir="${escapeHtml(parts.slice(0, index + 1).join('/'))}">${escapeHtml(part)}</button>`).join('')}`;
  pathEl.querySelectorAll('.file-path-link').forEach(button => button.addEventListener('click', () => loadFileList(button.dataset.dir)));
}

function initFileManager() { $('#btnRefreshFiles').addEventListener('click', () => loadFileList(AppState.fileListDir)); }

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
  return map[ext] || '📄';
}
