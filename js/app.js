/**
 * 主入口 - 事件绑定 & 初始化
 */

function switchTab(tabName) {
  const publicTabs = new Set(['connect']);
  if (!AppState.isAuthenticated && !publicTabs.has(tabName)) { $('#authOverlay')?.classList.add('active'); showToast('请先登录后继续操作', 'info'); return false; }
  $$('.tab').forEach(t => t.classList.toggle('active', t.dataset.tab === tabName));
  $$('.panel').forEach(p => p.classList.toggle('active', p.id === 'panel-' + tabName));
  EventBus.emit('tab:changed', tabName);

  if (tabName === 'files') loadFileList();
  if (tabName === 'terminal') requestAnimationFrame(() => TerminalTabs.active()?.fitAddon?.fit());
  if (tabName === 'software') loadSoftwareCatalog();
  if (tabName === 'admin') loadAdminConsole?.();
  return true;
}

function handleUploadClick() {
  if (AppState.uploadMode === 'oss') {
    startOSSUpload();
  } else if (AppState.uploadMode === 'remote') {
    startRemoteUpload();
  } else {
    startServerUpload();
  }
}

function updatePlatformFields() {
  const windows = $('#sshPlatform')?.value === 'windows';
  const field = $('#sshDesktopPortField');
  if (field) field.hidden = !windows;
}

function switchUploadMode(mode) {
  AppState.uploadMode = mode;
  $$('.mode-btn').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.mode === mode);
  });
  const label = mode === 'oss' ? 'OSS 云存储' : mode === 'remote' ? '当前 SSH 主机' : '面板服务器本地';
  const input = $('#uploadDir');
  if (input) input.placeholder = mode === 'remote' ? '请输入远程绝对目录，如 /var/www/app' : '如 videos/2026/（面板模式可留空）';
  updateUploadAvailability();
  if (typeof updateUploadLocationHint === 'function') updateUploadLocationHint();
  showToast(`上传模式: ${label}`, 'info');
}

function bindEvents() {
  // === Tabs ===
  $$('.tab').forEach(t => t.addEventListener('click', () => switchTab(t.dataset.tab)));

  // === Theme ===
  $('#themeToggle').addEventListener('click', toggleTheme);

  // === Connection ===
  $('#btnTestConn').addEventListener('click', testConnection);
  $('#btnSaveConn').addEventListener('click', saveSSHConfig);
  $('#btnUnlockSSH').addEventListener('click', unlockSSHPassword);
  ['sshHost', 'sshPort', 'sshDesktopPort', 'sshUser', 'sshPass', 'sshPrivateKey', 'sshPlatform', 'sshEnvironment', 'sshMonitorBackend'].forEach(id => $(`#${id}`).addEventListener('input', invalidateSSHConnection));
  $('#sshPlatform').addEventListener('change', () => { updatePlatformFields(); invalidateSSHConnection(); });

  // === Upload Mode ===
  $$('.mode-btn').forEach(btn => {
    btn.addEventListener('click', () => switchUploadMode(btn.dataset.mode));
  });

  // === Upload: 拖拽 & 选择 ===
  const dropZone = $('#dropZone');
  const fileInput = $('#fileInput');

  dropZone.addEventListener('click', () => fileInput.click());
  fileInput.addEventListener('change', e => { handleFiles(e.target.files); e.target.value = ''; });

  ['dragover', 'dragenter'].forEach(ev =>
    dropZone.addEventListener(ev, e => { e.preventDefault(); dropZone.classList.add('dragover'); }));
  ['dragleave', 'drop'].forEach(ev =>
    dropZone.addEventListener(ev, e => { e.preventDefault(); dropZone.classList.remove('dragover'); }));
  dropZone.addEventListener('drop', e => handleFiles(e.dataTransfer.files));

  // === Upload: 按钮 ===
  $('#btnUpload').addEventListener('click', handleUploadClick);
  $('#btnClearFiles').addEventListener('click', () => { AppState.files = []; renderUploadList(); });

  // === Terminal ===
  $('#btnConnectShell').addEventListener('click', connectShell);
  $('#btnDisconnectShell').addEventListener('click', disconnectShell);
  $('#btnSaveSettings').addEventListener('click', saveSettings);
  $('#btnChangePanelPassword').addEventListener('click', changePanelPassword);
}

// === 初始化 ===
document.addEventListener('DOMContentLoaded', () => {
  hydrateUiIcons();
  initTheme();
  loadSSHConfig();
  initHostList();
  bindEvents();
  updatePlatformFields();
  renderUploadList();
  initDirectoryManager();
  updateUploadAvailability();
  initErrorHandler();
  initAuth();
  initNetwork();
  initMonitor();
  initLogger();
  initOpsOverview();
  initAdminConsole();
  initFileManager();
  initTerminalQuickCommands();
  initTerminalActions();
  initSoftwareManager();
  initHotkeys();
  initAiAssistantV2();
  validateConfig();
  $('#panelVersion').textContent = APP_CONFIG.version;
  loadSettings();
});

function loadSettings() {
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem('panel_settings') || '{}') || {}; } catch { localStorage.removeItem('panel_settings'); }
  $('#settingDefaultDir').value = saved.defaultDir || '';
  $('#settingTerminalFont').value = saved.terminalFontSize || 14;
  $('#settingToastDuration').value = saved.toastDuration || APP_CONFIG.ui.toastDuration;
  $('#settingMonitorInterval').value = saved.monitorInterval || APP_CONFIG.monitor.refreshInterval;
  if (saved.defaultDir) $('#uploadDir').value = saved.defaultDir;
  if (typeof updateUploadLocationHint === 'function') updateUploadLocationHint();
}

function saveSettings() {
  const settings = { defaultDir: sanitizeDirPath($('#settingDefaultDir').value), terminalFontSize: Math.max(12, Math.min(20, Number($('#settingTerminalFont').value) || 14)), toastDuration: Math.max(1000, Number($('#settingToastDuration').value) || 3500), monitorInterval: Math.max(5000, Number($('#settingMonitorInterval').value) || 10000) };
  localStorage.setItem('panel_settings', JSON.stringify(settings));
  APP_CONFIG.ui.toastDuration = settings.toastDuration;
  APP_CONFIG.monitor.refreshInterval = settings.monitorInterval;
  TerminalTabs.sessions.forEach(session => { if (session.term) { session.term.options.fontSize = settings.terminalFontSize; session.fitAddon?.fit(); } });
  $('#uploadDir').value = settings.defaultDir;
  if (typeof updateUploadLocationHint === 'function') updateUploadLocationHint();
  const aiSaved = saveAiSettingsV2();
  if (aiSaved) showToast('设置已保存', 'success');
}

// 全局函数暴露（供 onclick 使用）
window.removeUploadFile = removeUploadFile;
window.openPreview = openPreview;
window.closePreview = closePreview;
