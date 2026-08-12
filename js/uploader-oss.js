/**
 * 阿里云 OSS 上传（STS 临时凭证方式）
 */

/** 获取 STS 临时凭证 */
async function getSTSToken() {
  // 缓存未过期则直接返回
  if (AppState.stsCache && new Date(AppState.stsCache.expiration) > new Date(Date.now() + 60000)) {
    return AppState.stsCache;
  }

  if (AppState.stsRefreshing) {
    // 等待其他请求完成
    await new Promise(resolve => setTimeout(resolve, 500));
    return getSTSToken();
  }

  AppState.stsRefreshing = true;
  try {
    const data = await http.get(APP_CONFIG.oss.stsTokenUrl);

    AppState.stsCache = {
      accessKeyId: data.AccessKeyId || data.accessKeyId,
      accessKeySecret: data.AccessKeySecret || data.accessKeySecret,
      securityToken: data.SecurityToken || data.securityToken,
      expiration: data.Expiration || data.expiration,
    };
    if (data.region) APP_CONFIG.oss.region = data.region;
    if (data.bucket) APP_CONFIG.oss.bucket = data.bucket;
    return AppState.stsCache;
  } catch (err) {
    showToast('OSS 凭证获取失败: ' + err.message, 'error');
    throw err;
  } finally {
    AppState.stsRefreshing = false;
  }
}

/** 上传单个文件到 OSS */
async function uploadToOSS(file, targetDir, signal, onProgress) {
  const sts = await getSTSToken();
  const { region, bucket, uploadPrefix } = APP_CONFIG.oss;
  if (!bucket || bucket === 'your-bucket-name' || !region) throw new Error('OSS bucket/region 尚未配置');

  const safeDir = sanitizeDirPath(targetDir);
  const prefix = String(uploadPrefix || '').replace(/^\/+|\/+$/g, '');
  const objectDir = [prefix, safeDir].filter(Boolean).join('/');
  const objectKey = `${objectDir ? `${objectDir}/` : ''}${Date.now()}_${file.name.replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_')}`;

  const endpoint = `https://${bucket}.${region}.aliyuncs.com`;
  const url = `${endpoint}/${encodeURIComponent(objectKey)}`;

  const date = new Date().toUTCString();
  const contentType = file.type || 'application/octet-stream';

  // 构建符合 OSS PostObject 规范的策略和 HMAC-SHA1 签名
  const policy = btoa(JSON.stringify({
    expiration: new Date(Date.now() + 3600000).toISOString(),
    conditions: [
      { bucket },
      ['starts-with', '$key', uploadPrefix],
      { 'x-oss-security-token': sts.securityToken },
      { success_action_status: '200' },
    ],
  }));
  const signature = await signOSSPostPolicy(policy, sts.accessKeySecret);

  // 使用 PostObject 方式上传
  const formData = new FormData();
  formData.append('key', objectKey);
  formData.append('OSSAccessKeyId', sts.accessKeyId);
  formData.append('policy', policy);
  formData.append('signature', signature);
  formData.append('x-oss-security-token', sts.securityToken);
  formData.append('success_action_status', '200');
  formData.append('Content-Type', contentType);
  formData.append('file', file);

  const res = await new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest(); xhr.open('POST', endpoint); xhr.onload = () => resolve({ ok: xhr.status >= 200 && xhr.status < 300, status: xhr.status, text: async () => xhr.responseText }); xhr.onerror = () => reject(new Error('OSS browser upload failed')); xhr.onabort = () => reject(Object.assign(new Error('OSS upload cancelled'), { name: 'AbortError' })); xhr.upload.onprogress = event => { if (event.lengthComputable) onProgress?.(event.loaded); }; signal?.addEventListener('abort', () => xhr.abort(), { once: true }); xhr.send(formData);
  });

  if (!res.ok) {
    const errText = await res.text();
    throw new Error(`OSS 上传失败 (${res.status}): ${errText}`);
  }

  return {
    url: APP_CONFIG.oss.cdnDomain
      ? `https://${APP_CONFIG.oss.cdnDomain}/${objectKey}`
      : url,
    objectKey,
    size: file.size,
  };
}

/** 批量 OSS 上传 */
async function startOSSUpload() {
  if (AppState.files.length === 0 || AppState.isUploading) return;

  AppState.isUploading = true;
  const generation = AppState.authGeneration;
  const controller = new AbortController();
  const requestId = uid();
  AppState.activeUploads.set(requestId, controller);
  const btn = $('#btnUpload');
  btn.disabled = true;
  setIconButton(btn, 'clock', 'OSS 上传中...');

  const progressEl = $('#uploadProgress');
  const fillEl = $('#progressFill');
  const textEl = $('#progressText');
  progressEl.style.display = 'flex';

  const targetDir = sanitizeDirPath($('#uploadDir').value.trim());
  let successCount = 0;
  let failCount = 0;

  for (let i = 0; i < AppState.files.length; i++) {
    if (generation !== AppState.authGeneration || !AppState.isAuthenticated) break;
    const file = AppState.files[i];
    const pct = Math.round(((i) / AppState.files.length) * 100);
    fillEl.style.width = pct + '%';
    textEl.textContent = `${pct}% (${i + 1}/${AppState.files.length})`;

    let task;
    try {
      task = await TransferCenter.create({ type: 'oss_upload', sourceName: file.name, fileName: file.name, destinationPath: targetDir, totalBytes: file.size });
      await uploadToOSS(file, targetDir, controller.signal, loaded => http.patch(`/api/transfers/${encodeURIComponent(task.id)}/progress`, { transferredBytes: loaded, phase: 'uploading' }).catch(() => {}));
      await http.post(`/api/transfers/${encodeURIComponent(task.id)}/complete`, { status: 'success', transferredBytes: file.size });
      successCount++;
    } catch (err) {
      if (task) await http.post(`/api/transfers/${encodeURIComponent(task.id)}/complete`, { status: err.name === 'AbortError' ? 'cancelled' : 'failed', errorCode: err.name === 'AbortError' ? 'TRANSFER_CANCELLED' : 'TRANSFER_OSS_FAILED', errorMessage: err.message }).catch(() => {});
      failCount++;
      console.error(`OSS 上传失败: ${file.name}`, err);
    }
  }

  AppState.activeUploads.delete(requestId);
  if (generation !== AppState.authGeneration) return;
  fillEl.style.width = '100%';
  textEl.textContent = '100%';

  AppState.isUploading = false;
  btn.disabled = false;
  setIconButton(btn, 'upload', '开始上传');

  if (failCount === 0) {
    showToast(`✅ OSS 上传完成！共 ${successCount} 个文件`, 'success');
  } else {
    showToast(`⚠️ 完成 ${successCount} 个，失败 ${failCount} 个`, 'error');
  }

  AppState.files = [];
  renderUploadList();
  setTimeout(() => { progressEl.style.display = 'none'; }, 2000);
}

async function signOSSPostPolicy(policy, accessKeySecret) {
  const key = await crypto.subtle.importKey('raw', new TextEncoder().encode(accessKeySecret), { name: 'HMAC', hash: 'SHA-1' }, false, ['sign']);
  const signature = await crypto.subtle.sign('HMAC', key, new TextEncoder().encode(policy));
  return btoa(String.fromCharCode(...new Uint8Array(signature)));
}
