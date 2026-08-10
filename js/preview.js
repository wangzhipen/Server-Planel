/**
 * 文件预览（图片/视频/文本）
 */

function openPreview(filename, dir = AppState.fileListDir || '') {
  const ext = getFileExt(filename);
  const { imageExtensions, videoExtensions, audioExtensions, textExtensions } = APP_CONFIG.preview;

  let type = 'unknown';
  if (imageExtensions.includes(ext)) type = 'image';
  else if (videoExtensions.includes(ext)) type = 'video';
  else if (audioExtensions.includes(ext)) type = 'audio';
  else if (textExtensions.includes(ext)) type = 'text';

  if (type === 'unknown') {
    showToast('该文件类型暂不支持预览', 'info');
    return;
  }

  showPreviewModal(filename, type, dir);
}

function showPreviewModal(filename, type, dir = '') {
  // 创建遮罩
  let overlay = $('#previewOverlay');
  if (overlay) overlay.remove();

  overlay = document.createElement('div');
  overlay.id = 'previewOverlay';
  overlay.className = 'preview-overlay';
  overlay.innerHTML = `
    <div class="preview-modal">
      <div class="preview-header">
        <span class="preview-title">👁 ${escapeHtml(filename)}</span>
        <button type="button" class="preview-close" aria-label="关闭预览">✕</button>
      </div>
      <div class="preview-body" id="previewBody">
        <p class="empty-hint">加载中...</p>
      </div>
    </div>
  `;
  document.body.appendChild(overlay);
  overlay.querySelector('.preview-close').addEventListener('click', closePreview);

  // 点击遮罩关闭
  overlay.addEventListener('click', (e) => {
    if (e.target === overlay) closePreview();
  });

  // ESC 关闭
  const escHandler = (e) => { if (e.key === 'Escape') closePreview(); };
  document.addEventListener('keydown', escHandler);
  overlay._escHandler = escHandler;

  // 加载内容
  const safeDir = sanitizeDirPath(dir);
  const path = [safeDir, filename].filter(Boolean).join('/');
  const fileUrl = getApiUrl(`/api/files/preview?path=${encodeURIComponent(path)}`);
  const body = $('#previewBody');
  loadPreviewContent(type, fileUrl, filename, body);
}

async function loadPreviewContent(type, fileUrl, filename, body) {
  try {
    const response = await fetch(fileUrl, { headers: { Authorization: `Bearer ${AppState.token}` } });
    if (!response.ok) throw new Error('预览加载失败');
    if (type === 'text') { body.innerHTML = `<pre class="preview-text">${escapeHtml((await response.text()).substring(0, 50000))}</pre>`; return; }
    const objectUrl = URL.createObjectURL(await response.blob());
    body.dataset.objectUrl = objectUrl;
    if (type === 'image') body.innerHTML = `<img src="${objectUrl}" alt="${escapeHtml(filename)}" style="max-width:100%;max-height:70vh;border-radius:8px;">`;
    if (type === 'video') body.innerHTML = `<video controls autoplay style="max-width:100%;max-height:70vh;border-radius:8px;"><source src="${objectUrl}"></video>`;
    if (type === 'audio') body.innerHTML = `<audio controls autoplay style="width:100%;"><source src="${objectUrl}"></audio>`;
  } catch (error) { body.innerHTML = `<p class="empty-hint">${escapeHtml(error.message)}</p>`; }
}

function closePreview() {
  const overlay = $('#previewOverlay');
  if (overlay) {
    if (overlay._escHandler) {
      document.removeEventListener('keydown', overlay._escHandler);
    }
    // 停止媒体播放
    const video = overlay.querySelector('video');
    const audio = overlay.querySelector('audio');
    if (video) video.pause();
    if (audio) audio.pause();
    const objectUrl = overlay.querySelector('#previewBody')?.dataset.objectUrl;
    if (objectUrl) URL.revokeObjectURL(objectUrl);
    overlay.remove();
  }
}
