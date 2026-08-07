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
        <button class="preview-close" onclick="closePreview()">✕</button>
      </div>
      <div class="preview-body" id="previewBody">
        <p class="empty-hint">加载中...</p>
      </div>
    </div>
  `;
  document.body.appendChild(overlay);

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
  const fileUrl = getApiUrl('/uploads/' + [safeDir, filename].filter(Boolean).map(encodeURIComponent).join('/'));
  const body = $('#previewBody');

  switch (type) {
    case 'image':
      body.innerHTML = `<img src="${fileUrl}" alt="${escapeHtml(filename)}" style="max-width:100%;max-height:70vh;border-radius:8px;">`;
      break;
    case 'video':
      body.innerHTML = `<video controls autoplay style="max-width:100%;max-height:70vh;border-radius:8px;"><source src="${fileUrl}"></video>`;
      break;
    case 'audio':
      body.innerHTML = `<audio controls autoplay style="width:100%;"><source src="${fileUrl}"></audio>`;
      break;
    case 'text':
      fetch(fileUrl)
        .then(r => r.text())
        .then(text => {
          body.innerHTML = `<pre class="preview-text">${escapeHtml(text.substring(0, 50000))}</pre>`;
        })
        .catch(() => {
          body.innerHTML = '<p class="empty-hint">加载失败</p>';
        });
      break;
  }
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
    overlay.remove();
  }
}
