const UploadState = Object.freeze({ IDLE: 'idle', VALIDATING: 'validating', UPLOADING: 'uploading', MERGING: 'merging', SUCCESS: 'success', ERROR: 'error', CANCELLED: 'cancelled' });
let currentUploadState = UploadState.IDLE;

function setUploadState(state, options = {}) {
  currentUploadState = state;
  const btn = $('#btnUpload'); const progress = $('#uploadProgress');
  const busy = [UploadState.VALIDATING, UploadState.UPLOADING, UploadState.MERGING].includes(state);
  AppState.isUploading = busy;
  if (btn) { btn.disabled = busy || AppState.files.length === 0 || !canUseSelectedUploadMode(); setIconButton(btn, busy ? 'clock' : 'upload', busy ? (options.label || '上传中...') : '开始上传'); }
  if (progress && options.hideProgress) progress.style.display = 'none';
}

function finishUploadState(state, options = {}) {
  setUploadState(state, options);
  if (state !== UploadState.SUCCESS) updateUploadAvailability();
}

/**
 * 服务器文件上传
 */

function handleFiles(fileList) {
  const maxFiles = APP_CONFIG.limits.maxFiles;
  const maxSize = APP_CONFIG.limits.maxFileSize;

  for (const file of fileList) {
    if (AppState.files.length >= maxFiles) {
      showToast(`最多 ${maxFiles} 个文件`, 'error');
      break;
    }
    if (file.size > maxSize) {
      showToast(`${file.name} 超过大小限制`, 'error');
      continue;
    }
    // 扩展名检查（如果配置了白名单）
    if (APP_CONFIG.limits.allowedExtensions.length > 0) {
      const ext = getFileExt(file.name);
      if (!APP_CONFIG.limits.allowedExtensions.includes(ext)) {
        showToast(`${file.name} 类型不允许`, 'error');
        continue;
      }
    }
    AppState.files.push(file);
  }
  renderUploadList();
}

function removeUploadFile(idx) {
  AppState.files.splice(idx, 1);
  renderUploadList();
}

function renderUploadList() {
  const list = $('#uploadList');
  const btn = $('#btnUpload');
  const summary = $('#uploadSummary');

  if (AppState.files.length === 0) {
    list.innerHTML = '';
    summary.hidden = true;
    btn.disabled = true;
    return;
  }

  // 上传是连接后的操作，UI 状态与前置守卫保持一致
  btn.disabled = !canUseSelectedUploadMode() || AppState.isUploading;
  const totalSize = AppState.files.reduce((total, file) => total + file.size, 0);
  summary.hidden = false;
  summary.textContent = `已选 ${AppState.files.length} 个文件 · ${formatSize(totalSize)}${AppState.connected ? '' : ' · 请先测试 SSH 连接'}`;
  list.innerHTML = AppState.files.map((f, i) => `
    <div class="upload-item">
      <span>📄</span>
      <span class="name">${escapeHtml(f.name)}</span>
      <span class="size">${formatSize(f.size)}</span>
      <button type="button" class="remove" data-remove-index="${i}" aria-label="移除文件">✕</button>
    </div>
  `).join('');
  list.querySelectorAll('[data-remove-index]').forEach(button => {
    button.addEventListener('click', () => removeUploadFile(Number(button.dataset.removeIndex)));
  });
}

async function startServerUpload() {
  if (!AppState.connected) {
    showToast('请先在「连接」页面测试连接', 'error');
    return;
  }
  if (AppState.files.length === 0 || AppState.isUploading) return;

  setUploadState(UploadState.VALIDATING, { label: '正在校验...' });
  const generation = AppState.authGeneration;
  setUploadState(UploadState.UPLOADING, { label: '上传中...' });
  const btn = $('#btnUpload');
  btn.disabled = true;
  setIconButton(btn, 'clock', '上传中...');

  const progressEl = $('#uploadProgress');
  const fillEl = $('#progressFill');
  const textEl = $('#progressText');
  progressEl.style.display = 'flex';
  fillEl.style.width = '0%';
  textEl.textContent = '0%';

  const formData = new FormData();
  const targetDir = sanitizeDirPath($('#uploadDir').value.trim());
  if (targetDir) addDirToHistory(targetDir);
  if (AppState.files.some(file => file.size > APP_CONFIG.limits.chunkThreshold)) {
    try {
      for (let index = 0; index < AppState.files.length; index++) await uploadLargeFile(AppState.files[index], targetDir, index, AppState.files.length, generation);
      showToast(`分片上传完成，文件已保存到 /uploads/${targetDir ? `${targetDir}/` : ''}`, 'success');
      AppState.files = [];
      renderUploadList();
      loadFileList(targetDir);
      EventBus.emit('upload:complete');
    } catch (error) { showToast(error.message, 'error'); }
    finally { AppState.isUploading = false; setIconButton(btn, 'upload', '开始上传'); updateUploadAvailability(); setTimeout(() => { progressEl.style.display = 'none'; }, 2000); }
    return;
  }
  if (targetDir) formData.append('targetDir', targetDir);
  let transferTasks = [];
  try {
    transferTasks = await Promise.all(AppState.files.map(file => TransferCenter.create({ type: 'local_upload', sourceName: file.name, fileName: file.name, destinationPath: targetDir, totalBytes: file.size })));
    formData.append('transferTaskIds', JSON.stringify(transferTasks.map(task => task.id)));
  } catch (error) { AppState.isUploading = false; setIconButton(btn, 'upload', '开始上传'); updateUploadAvailability(); showToast(`无法创建传输任务：${error.message}`, 'error'); return; }

  AppState.files.forEach(f => formData.append('files', f));

  try {
    const xhr = new XMLHttpRequest();
    const requestId = uid();
    AppState.activeUploads.set(requestId, xhr);
    const cleanupRequest = () => AppState.activeUploads.delete(requestId);
    xhr.open('POST', getApiUrl('/api/upload'));
    if (AppState.token) xhr.setRequestHeader('Authorization', `Bearer ${AppState.token}`);

    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) {
        const pct = Math.round((e.loaded / e.total) * 100);
        fillEl.style.width = pct + '%';
        textEl.textContent = pct + '%';
      }
    };

    xhr.onload = () => {
      cleanupRequest();
      if (generation !== AppState.authGeneration) return;
      AppState.isUploading = false;
      btn.disabled = false;
      setIconButton(btn, 'upload', '开始上传');

      if (xhr.status === 200) {
        let data;
        try { data = JSON.parse(xhr.responseText); } catch { showToast('服务器返回了无效的上传响应', 'error'); progressEl.style.display = 'none'; return; }
        if (!data.success) { showToast(data.message || '上传失败', 'error'); progressEl.style.display = 'none'; return; }
        showToast(`✅ 上传成功！文件已保存到 /uploads/${targetDir ? `${targetDir}/` : ''}`, 'success');
        AppState.files = [];
        renderUploadList();
        fillEl.style.width = '100%';
        textEl.textContent = '100%';
        setTimeout(() => { progressEl.style.display = 'none'; }, 2000);
        loadFileList(targetDir);
        EventBus.emit('upload:complete');
      } else {
        showToast('上传失败: ' + xhr.statusText, 'error');
        transferTasks.forEach(task => http.post(`/api/transfers/${encodeURIComponent(task.id)}/complete`, { status: 'failed', errorCode: 'TRANSFER_BROWSER_ABORTED', errorMessage: xhr.statusText }).catch(() => {}));
        progressEl.style.display = 'none';
      }
    };

    xhr.onerror = () => {
      cleanupRequest();
      if (generation !== AppState.authGeneration) return;
      AppState.isUploading = false;
      btn.disabled = false;
      setIconButton(btn, 'upload', '开始上传');
      progressEl.style.display = 'none';
      transferTasks.forEach(task => http.post(`/api/transfers/${encodeURIComponent(task.id)}/complete`, { status: 'failed', errorCode: 'TRANSFER_BROWSER_NETWORK_ERROR', errorMessage: 'Browser upload request failed' }).catch(() => {}));
      showToast('网络错误，上传失败', 'error');
    };

    xhr.send(formData);
  } catch (err) {
    AppState.isUploading = false;
    btn.disabled = false;
    setIconButton(btn, 'upload', '开始上传');
    progressEl.style.display = 'none';
    showToast('上传异常: ' + err.message, 'error');
  }
}

async function startRemoteUpload() {
  const agentMode = AppState.sshConfig?.connectionMode === 'agent';
  if (!agentMode && String(AppState.sshConfig?.platform || 'linux').toLowerCase() === 'windows') {
    showToast('Windows 连接当前只验证 RDP。使用远程 SFTP 前，请为该主机单独启用并验证 OpenSSH 管理通道。', 'error');
    return;
  }
  if (!agentMode && !isCurrentSSHConnectionVerified()) {
    showToast('请先测试当前 SSH 主机连接', 'error');
    return;
  }
  if (!agentMode && !isConnectionTicketFresh()) {
    if (!AppState.activeHostId) return showToast('SSH 连接票据已失效，请重新测试主机连接', 'error');
    try { await ensureSavedHostConnection(AppState.activeHostId); } catch (error) { return showToast(error.message, 'error'); }
  }
  if (!agentMode && AppState.activeHostId) {
    try { AppState.connectionTicket = await HostStore.issueTicket(AppState.activeHostId, 'upload'); } catch (error) { return showToast(error.message, 'error'); }
  }
  const targetDir = $('#uploadDir').value.trim().replace(/\\/g, '/').replace(/\/{2,}/g, '/');
  if (!targetDir.startsWith('/')) {
    showToast('远程上传目录必须填写绝对路径，例如 /var/www/app', 'error');
    return;
  }
  if (AppState.files.length === 0 || AppState.isUploading) return;
  AppState.isUploading = true;
  const generation = AppState.authGeneration;
  const btn = $('#btnUpload'); const progressEl = $('#uploadProgress'); const fillEl = $('#progressFill'); const textEl = $('#progressText');
  btn.disabled = true; progressEl.style.display = 'flex'; fillEl.style.width = '0%'; textEl.textContent = '0%';
  const cfg = AppState.sshConfig;
  const formData = new FormData();
  formData.append('connectionTicket', AppState.connectionTicket || ''); formData.append('hostId', cfg.hostId || AppState.activeHostId); formData.append('targetDir', targetDir);
  AppState.files.forEach(file => formData.append('files', file));
  try {
    const xhr = new XMLHttpRequest();
    const requestId = uid();
    AppState.activeUploads.set(requestId, xhr);
    const cleanupRequest = () => AppState.activeUploads.delete(requestId);
    xhr.open('POST', getApiUrl('/api/upload/remote'));
    if (AppState.token) xhr.setRequestHeader('Authorization', `Bearer ${AppState.token}`);
    if (AppState.connectionTicket) xhr.setRequestHeader('X-Connection-Ticket', AppState.connectionTicket);
    xhr.setRequestHeader('X-Host-Id', cfg.hostId || AppState.activeHostId);
    xhr.upload.onprogress = event => { if (event.lengthComputable) { const percent = Math.round(event.loaded / event.total * 100); fillEl.style.width = `${percent}%`; textEl.textContent = `${percent}%`; } };
    xhr.onload = () => {
      cleanupRequest();
      if (generation !== AppState.authGeneration) return;
      AppState.isUploading = false; btn.disabled = false;
      if (xhr.status === 200 || xhr.status === 202) {
        try {
          JSON.parse(xhr.responseText);
          showToast(xhr.status === 202 ? `远程传输任务已创建：${cfg.host}:${targetDir}` : `远程上传完成：${cfg.host}:${targetDir}`, 'success');
          AppState.files = []; renderUploadList(); fillEl.style.width = '100%'; textEl.textContent = '100%'; EventBus.emit('upload:complete');
          setTimeout(() => { progressEl.style.display = 'none'; }, 2000);
        } catch { progressEl.style.display = 'none'; showToast('远程上传响应格式无效', 'error'); }
      } else {
        let message = xhr.statusText; try { message = JSON.parse(xhr.responseText).message || message; } catch { /* ignore */ }
        showToast(message, 'error'); progressEl.style.display = 'none';
      }
    };
    xhr.onerror = () => { cleanupRequest(); if (generation !== AppState.authGeneration) return; AppState.isUploading = false; btn.disabled = false; progressEl.style.display = 'none'; showToast('远程上传网络错误', 'error'); };
    xhr.send(formData);
  } catch (error) { AppState.isUploading = false; btn.disabled = false; progressEl.style.display = 'none'; showToast(`远程上传失败：${error.message}`, 'error'); }
}

async function uploadLargeFile(file, targetDir, fileIndex, fileCount, generation = AppState.authGeneration) {
  if (generation !== AppState.authGeneration || !AppState.isAuthenticated) throw new Error('登录态已失效');
  const chunkSize = APP_CONFIG.limits.chunkSize;
  const totalChunks = Math.ceil(file.size / chunkSize);
  const normalizedTargetDir = String(targetDir || '').replace(/\\/g, '/').replace(/\/{2,}/g, '/');
  const key = `panel_upload_${encodeURIComponent(file.name)}_${file.size}_${file.lastModified}_${encodeURIComponent(normalizedTargetDir)}`;
  let uploadId = sessionStorage.getItem(key);
  let transferTaskId = sessionStorage.getItem(`${key}_task`);
  if (!uploadId) {
    const data = await http.post('/api/upload/init', { name: file.name, totalChunks, totalSize: file.size, targetDir, transferTaskId });
    uploadId = data.uploadId;
    transferTaskId = data.transferTaskId || transferTaskId;
    sessionStorage.setItem(key, uploadId);
    if (transferTaskId) sessionStorage.setItem(`${key}_task`, transferTaskId);
  }
  let uploaded = new Set();
  try {
    const status = await http.get(`/api/upload/status/${uploadId}`); uploaded = new Set(status.uploaded);
    transferTaskId = status.transferTaskId || transferTaskId;
    if (transferTaskId) { const task = await http.get(`/api/transfers/${encodeURIComponent(transferTaskId)}`); if (task.task?.status === 'interrupted') await http.post(`/api/transfers/${encodeURIComponent(transferTaskId)}/resume`, {}); }
  } catch { sessionStorage.removeItem(key); sessionStorage.removeItem(`${key}_task`); return uploadLargeFile(file, targetDir, fileIndex, fileCount, generation); }
  for (let index = 0; index < totalChunks; index++) {
    if (generation !== AppState.authGeneration || !AppState.isAuthenticated) throw new Error('登录态已失效');
    if (!uploaded.has(index)) {
      const form = new FormData();
      form.append('uploadId', uploadId); form.append('index', index); form.append('chunk', file.slice(index * chunkSize, Math.min(file.size, (index + 1) * chunkSize)), file.name);
      await http.request('/api/upload/chunk', { method: 'POST', body: form }, 0, 0);
    }
    const done = index + 1;
    const percent = Math.round(((fileIndex + done / totalChunks) / fileCount) * 100);
    $('#progressFill').style.width = `${percent}%`;
    $('#progressText').textContent = `已上传 ${done}/${totalChunks} 分片 (${percent}%)`;
  }
  if (generation !== AppState.authGeneration || !AppState.isAuthenticated) throw new Error('登录态已失效');
  await http.post('/api/upload/merge', { uploadId });
  sessionStorage.removeItem(key); sessionStorage.removeItem(`${key}_task`);
}

function canUseSelectedUploadMode() {
  if (!AppState.connected) return false;
  if (AppState.uploadMode !== 'remote') return true;
  if (AppState.sshConfig?.connectionMode === 'agent') return Boolean(AppState.activeHostId && AppState.connected);
  return String(AppState.sshConfig?.platform || 'linux').toLowerCase() !== 'windows' && isConnectionTicketFresh();
}

function updateUploadAvailability() {
  const btn = $('#btnUpload');
  if (btn) btn.disabled = AppState.files.length === 0 || !canUseSelectedUploadMode() || AppState.isUploading;
}
