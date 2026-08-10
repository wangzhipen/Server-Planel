/**
 * 目录管理（预设目录 + 历史记录）
 */

function initDirectoryManager() {
  const input = $('#uploadDir');
  const presetContainer = $('#dirPresets');
  if (!input || !presetContainer) return;

  // 渲染预设目录按钮
  renderDirPresets();

  // 加载历史
  loadDirHistory();
  updateUploadLocationHint();

  // 输入变化时更新状态
  input.addEventListener('input', debounce(() => {
    AppState.targetDir = sanitizeDirPath(input.value.trim());
    updateUploadLocationHint();
  }, 300));

  // 回车添加到历史
  input.addEventListener('keydown', (e) => {
    if (e.key === 'Enter') {
      const dir = sanitizeDirPath(input.value.trim());
      if (dir) addDirToHistory(dir);
    }
  });
}

function renderDirPresets() {
  const container = $('#dirPresets');
  if (!container) return;

  container.innerHTML = APP_CONFIG.directory.presets.map(p => `
    <button class="dir-preset-btn" data-dir="${escapeHtml(p.value)}" title="${escapeHtml(p.label)}">
      ${escapeHtml(p.label)}
    </button>
  `).join('');

  container.querySelectorAll('.dir-preset-btn').forEach(btn => {
    btn.addEventListener('click', () => {
      $('#uploadDir').value = btn.dataset.dir;
      AppState.targetDir = btn.dataset.dir;
      updateUploadLocationHint();
      showToast(`目录切换为: ${btn.dataset.dir || '根目录'}`, 'info');
    });
  });
}

function loadDirHistory() {
  try {
    const raw = localStorage.getItem(APP_CONFIG.directory.storageKey);
    AppState.dirHistory = raw ? JSON.parse(raw) : [];
    renderDirHistory();
  } catch {
    AppState.dirHistory = [];
  }
}

function addDirToHistory(dir) {
  if (!dir) return;
  // 去重
  AppState.dirHistory = AppState.dirHistory.filter(d => d !== dir);
  AppState.dirHistory.unshift(dir);
  // 限制长度
  if (AppState.dirHistory.length > APP_CONFIG.directory.maxHistory) {
    AppState.dirHistory = AppState.dirHistory.slice(0, APP_CONFIG.directory.maxHistory);
  }
  localStorage.setItem(APP_CONFIG.directory.storageKey, JSON.stringify(AppState.dirHistory));
  renderDirHistory();
}

function renderDirHistory() {
  const container = $('#dirHistory');
  if (!container) return;

  if (AppState.dirHistory.length === 0) {
    container.innerHTML = '<span class="dir-history-empty">暂无历史</span>';
    return;
  }

  container.innerHTML = AppState.dirHistory.map(d => `
    <span class="dir-history-item" data-dir="${escapeHtml(d)}">${escapeHtml(d)}</span>
  `).join('');

  container.querySelectorAll('.dir-history-item').forEach(el => {
    el.addEventListener('click', () => {
      $('#uploadDir').value = el.dataset.dir;
      AppState.targetDir = el.dataset.dir;
      updateUploadLocationHint();
    });
  });
}

function updateUploadLocationHint() {
  const hint = $('#uploadLocationHint');
  if (!hint) return;
  const rawDir = $('#uploadDir')?.value.trim() || AppState.targetDir || '';
  const dir = AppState.uploadMode === 'remote' ? rawDir.replace(/\\/g, '/').replace(/\/{2,}/g, '/') : sanitizeDirPath(rawDir);
  if (AppState.uploadMode === 'remote') {
    const host = AppState.sshConfig?.host || '当前 SSH 主机';
    hint.textContent = `实际保存位置：${host} ${dir || '（请输入远程绝对目录）'}（通过 SFTP 上传）`;
  } else if (AppState.uploadMode === 'oss') {
    hint.textContent = `实际保存位置：OSS /${dir || '根目录'}（以 OSS 配置为准）`;
  } else {
    hint.textContent = `实际保存位置：面板服务器 /uploads/${dir ? `${dir}/` : ''}（文件管理中打开此目录查看）`;
  }
}
