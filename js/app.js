/**
 * 主入口 - 事件绑定 & 初始化
 */

function switchTab(tabName) {
  return PanelRouter?.navigate(tabName, { hostId: HostContext?.getCurrentHostId?.() || AppState.activeHostId }) || false;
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

function activateSettingsTab(tab = 'general') {
  const selected = ['general', 'credentials', 'ai', 'security'].includes(tab) ? tab : 'general';
  document.querySelectorAll('[data-settings-tab]').forEach(button => { const active = button.dataset.settingsTab === selected; button.classList.toggle('active', active); button.setAttribute('aria-selected', String(active)); });
  document.querySelectorAll('[data-settings-pane]').forEach(pane => pane.classList.toggle('active', pane.dataset.settingsPane === selected));
}

function updateSettingsSaveState(label, tone = '') { const node = $('#settingsSaveState'); if (!node) return; node.textContent = label; node.className = `ui-save-state ${tone}`.trim(); }

function updatePlatformFields() {
  if (typeof currentConnectionMode === 'function' && currentConnectionMode() === 'agent') return;
  const windows = $('#sshPlatform')?.value === 'windows';
  const field = $('#sshDesktopPortField');
  if (field) field.hidden = !windows;
}

function switchUploadMode(mode) {
  AppState.uploadMode = mode;
  $$('.mode-btn').forEach(btn => {
    btn.classList.toggle('active', btn.dataset.mode === mode);
  });
  const label = mode === 'oss' ? 'OSS 云存储' : mode === 'remote' ? (AppState.sshConfig?.connectionMode === 'agent' ? '当前 Agent 主机' : '当前 SSH 主机') : '面板服务器本地';
  const input = $('#uploadDir');
  if (input) input.placeholder = mode === 'remote' ? '请输入远程绝对目录，如 /var/www/app' : '如 videos/2026/（面板模式可留空）';
  updateUploadAvailability();
  if (typeof updateUploadLocationHint === 'function') updateUploadLocationHint();
  showToast(`上传模式: ${label}`, 'info');
}

function bindEvents() {
  // === Theme ===
  $('#themeToggle').addEventListener('click', toggleTheme);
  EventBus.on('auth:changed', () => updateConnIndicator(AppState.connected));

  // === Connection ===
  $('#btnTestConn').addEventListener('click', testConnection);
  $('#btnSaveConn').addEventListener('click', saveSSHConfig);
  $('#btnUnlockSSH').addEventListener('click', unlockSSHPassword);
  document.querySelectorAll('[data-connection-mode]').forEach(button => button.addEventListener('click', () => { updateConnectionMode(button.dataset.connectionMode); invalidateSSHConnection(); }));
  $('#btnCopyAgentToken')?.addEventListener('click', copyAgentRegistrationToken);
  $('#btnCopyAgentCommand')?.addEventListener('click', copyAgentInstallCommand);
  $('#btnIssueAgentToken')?.addEventListener('click', issueAgentRegistrationToken);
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
  document.querySelectorAll('[data-settings-tab]').forEach(button => button.addEventListener('click', () => activateSettingsTab(button.dataset.settingsTab)));
  document.querySelectorAll('[data-settings-route]').forEach(button => button.addEventListener('click', () => switchTab(button.dataset.settingsRoute)));
  $('#panel-settings')?.addEventListener('input', event => { if (event.target.matches('input, select, textarea')) updateSettingsSaveState('有修改', 'dirty'); });
}

let authenticatedApplicationInitialized = false;

async function initAuthenticatedApplication() {
  if (!AppState.isAuthenticated || AppState.authStatus !== 'authenticated') return false;
  if (!authenticatedApplicationInitialized) {
    authenticatedApplicationInitialized = true;
    initMonitor();
    initAlerts();
    initLogger();
    initOpsOverview();
    initHostOperations();
    initAdminConsole();
    initFileManager();
    initTerminalQuickCommands();
    initTerminalActions();
    initSoftwareManager();
    TransferCenter.init();
    await AIConfigStore.load();
    AIAssistantWidget.init();
    activateSettingsTab();
  }
  await loadSettings();
  const initialPanelState = PanelRouter?.readHash?.();
  const route = initialPanelState?.route && PanelModuleRegistry?.byRoute(initialPanelState.route) ? initialPanelState.route : 'connect';
  await PanelRouter.navigate(route, { hostId: HostContext?.getCurrentHostId?.() || '', force: true });
  return true;
}

// === 初始化 ===
document.addEventListener('DOMContentLoaded', async () => {
  hydrateUiIcons();
  initTheme();
  loadSSHConfig();
  initHostList();
  initPanelFramework?.();
  bindEvents();
  updatePlatformFields();
  updateConnectionMode();
  renderUploadList();
  initDirectoryManager();
  updateUploadAvailability();
  initErrorHandler();
  initNetwork();
  initHotkeys();
  validateConfig();
  $('#panelVersion').textContent = APP_CONFIG.version;
  await initAuth();
  if (AppState.isAuthenticated) await initAuthenticatedApplication();
  else await PanelRouter.navigate('connect', { force: true });
  EventBus.on('auth:changed', authenticated => { if (authenticated) { loadSettings(); aiV2RefreshConversations?.(); } });
});

function ensureMonitoringSettingFields() {
  if ($('#settingMonitorSampleInterval')) return;
  const reference = $('#settingMonitorInterval')?.closest('.form-field');
  if (!reference) return;
  const fields = [
    ['settingMonitorSampleInterval', '后台采样间隔（秒）', 30, 3600], ['settingMonitorRetention', '监控数据保留（天）', 1, 90], ['settingMonitorConcurrency', '后台采样并发数', 1, 20], ['settingAlertHistoryRetention', '告警历史保留（天）', 1, 365], ['settingNotificationHistoryRetention', '通知历史保留（天）', 1, 365], ['settingSoftwareTaskConcurrency', '软件任务并发数', 1, 10], ['settingSoftwareTaskTimeout', '软件任务超时（秒）', 60, 7200], ['settingSoftwareTaskRetention', '软件任务保留（天）', 1, 365], ['settingSoftwareTaskLogRetention', '软件任务日志保留（天）', 1, 365], ['settingTransferConcurrency', '文件传输总并发数', 1, 10], ['settingTransferHostConcurrency', '单主机传输并发数', 1, 5], ['settingTransferHistoryRetention', '传输历史保留（天）', 1, 365], ['settingTransferTempRetention', '临时文件保留（小时）', 1, 168], ['settingTransferProgressPersist', '传输进度写入间隔（毫秒）', 250, 5000],
  ];
  fields.forEach(([id, label, min, max]) => {
    const field = document.createElement('div'); field.className = 'form-field';
    field.innerHTML = `<label for="${id}">${escapeHtml(label)}</label><input type="number" id="${id}" min="${min}" max="${max}">`;
    reference.parentElement.appendChild(field);
  });
}

function applyPanelSettings(saved = {}) {
  ensureMonitoringSettingFields();
  $('#settingDefaultDir').value = saved.defaultDir || '';
  $('#settingTerminalFont').value = saved.terminalFontSize || 14;
  $('#settingToastDuration').value = saved.toastDuration || APP_CONFIG.ui.toastDuration;
  $('#settingMonitorInterval').value = saved.monitorInterval || APP_CONFIG.monitor.refreshInterval;
  $('#settingMonitorSampleInterval').value = saved.monitorSampleIntervalSeconds || APP_CONFIG.monitor.sampleIntervalSeconds;
  $('#settingMonitorRetention').value = saved.monitorRetentionDays || APP_CONFIG.monitor.retentionDays;
  $('#settingMonitorConcurrency').value = saved.monitorMaxConcurrency || APP_CONFIG.monitor.maxConcurrency;
  $('#settingAlertHistoryRetention').value = saved.alertHistoryRetentionDays || 90;
  $('#settingNotificationHistoryRetention').value = saved.notificationHistoryRetentionDays || 30;
  $('#settingSoftwareTaskConcurrency').value = saved.softwareTaskMaxConcurrency || 2;
  $('#settingSoftwareTaskTimeout').value = saved.softwareTaskTimeoutSeconds || 1800;
  $('#settingSoftwareTaskRetention').value = saved.softwareTaskRetentionDays || 90;
  $('#settingSoftwareTaskLogRetention').value = saved.softwareTaskLogRetentionDays || 30;
  $('#settingTransferConcurrency').value = saved.transferMaxConcurrency || 4;
  $('#settingTransferHostConcurrency').value = saved.transferHostMaxConcurrency || 2;
  $('#settingTransferHistoryRetention').value = saved.transferHistoryRetentionDays || 30;
  $('#settingTransferTempRetention').value = saved.transferTempRetentionHours || 24;
  $('#settingTransferProgressPersist').value = saved.transferProgressPersistIntervalMs || 500;
  if (saved.defaultDir) $('#uploadDir').value = saved.defaultDir;
  APP_CONFIG.ui.toastDuration = Number(saved.toastDuration) || APP_CONFIG.ui.toastDuration;
  APP_CONFIG.monitor.refreshInterval = Number(saved.monitorInterval) || APP_CONFIG.monitor.refreshInterval;
  APP_CONFIG.monitor.sampleIntervalSeconds = Number(saved.monitorSampleIntervalSeconds) || APP_CONFIG.monitor.sampleIntervalSeconds;
  APP_CONFIG.monitor.retentionDays = Number(saved.monitorRetentionDays) || APP_CONFIG.monitor.retentionDays;
  APP_CONFIG.monitor.maxConcurrency = Number(saved.monitorMaxConcurrency) || APP_CONFIG.monitor.maxConcurrency;
  if (typeof updateUploadLocationHint === 'function') updateUploadLocationHint();
}

async function loadSettings() {
  let saved = {};
  try { saved = JSON.parse(localStorage.getItem('panel_settings') || '{}') || {}; } catch { localStorage.removeItem('panel_settings'); }
  applyPanelSettings(saved);
  if (!AppState.isAuthenticated) return;
  try { const data = await http.get('/api/settings/panel'); if (data.settings) { saved = { ...saved, ...data.settings }; localStorage.setItem('panel_settings', JSON.stringify(saved)); applyPanelSettings(saved); } } catch (error) { console.warn('[SETTINGS_LOAD_FAILED]', error.message); }
}

async function saveSettings() {
  updateSettingsSaveState('保存中', 'saving');
  const settings = { defaultDir: sanitizeDirPath($('#settingDefaultDir').value), terminalFontSize: Math.max(12, Math.min(20, Number($('#settingTerminalFont').value) || 14)), toastDuration: Math.max(1000, Number($('#settingToastDuration').value) || 3500), monitorInterval: Math.max(5000, Number($('#settingMonitorInterval').value) || 10000), monitorSampleIntervalSeconds: Math.max(30, Math.min(3600, Number($('#settingMonitorSampleInterval').value) || 60)), monitorRetentionDays: Math.max(1, Math.min(90, Number($('#settingMonitorRetention').value) || 7)), monitorMaxConcurrency: Math.max(1, Math.min(20, Number($('#settingMonitorConcurrency').value) || 5)), alertHistoryRetentionDays: Math.max(1, Math.min(365, Number($('#settingAlertHistoryRetention').value) || 90)), notificationHistoryRetentionDays: Math.max(1, Math.min(365, Number($('#settingNotificationHistoryRetention').value) || 30)), softwareTaskMaxConcurrency: Math.max(1, Math.min(10, Number($('#settingSoftwareTaskConcurrency').value) || 2)), softwareTaskTimeoutSeconds: Math.max(60, Math.min(7200, Number($('#settingSoftwareTaskTimeout').value) || 1800)), softwareTaskRetentionDays: Math.max(1, Math.min(365, Number($('#settingSoftwareTaskRetention').value) || 90)), softwareTaskLogRetentionDays: Math.max(1, Math.min(365, Number($('#settingSoftwareTaskLogRetention').value) || 30)), transferMaxConcurrency: Math.max(1, Math.min(10, Number($('#settingTransferConcurrency').value) || 4)), transferHostMaxConcurrency: Math.max(1, Math.min(5, Number($('#settingTransferHostConcurrency').value) || 2)), transferHistoryRetentionDays: Math.max(1, Math.min(365, Number($('#settingTransferHistoryRetention').value) || 30)), transferTempRetentionHours: Math.max(1, Math.min(168, Number($('#settingTransferTempRetention').value) || 24)), transferProgressPersistIntervalMs: Math.max(250, Math.min(5000, Number($('#settingTransferProgressPersist').value) || 500)) };
  localStorage.setItem('panel_settings', JSON.stringify(settings));
  applyPanelSettings(settings);
  TerminalTabs.sessions.forEach(session => { if (session.term) { session.term.options.fontSize = settings.terminalFontSize; session.fitAddon?.fit(); } });
  try { if (AppState.isAuthenticated) await http.put('/api/settings/panel', settings); } catch (error) { updateSettingsSaveState('保存失败', 'error'); showToast(`设置仅保存在当前浏览器：${error.message}`, 'info'); return; }
  const aiSaved = saveAiSettingsV2();
  if (aiSaved) { updateSettingsSaveState('保存成功', 'success'); showToast('设置已保存', 'success'); }
}

// 全局函数暴露（供 onclick 使用）
window.removeUploadFile = removeUploadFile;
window.openPreview = openPreview;
window.closePreview = closePreview;
