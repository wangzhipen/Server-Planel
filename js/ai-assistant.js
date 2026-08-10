/**
 * Floating AI assistant. Keeps provider settings local and sends only safe UI context to the chat proxy.
 */
const AI_SETTINGS_KEY = 'panel_ai_settings';
const AI_KEY_STORAGE = 'panel_ai_api_key';

function getAiSettings() {
  let stored = {};
  try { stored = JSON.parse(localStorage.getItem(AI_SETTINGS_KEY) || '{}') || {}; } catch { stored = {}; }
  return { baseUrl: stored.baseUrl || 'https://api.openai.com/v1', model: stored.model || 'gpt-4o-mini', apiKey: sessionStorage.getItem(AI_KEY_STORAGE) || '' };
}

function saveAiSettings() {
  const settings = { baseUrl: $('#settingAiBaseUrl').value.trim().replace(/\/$/, ''), model: $('#settingAiModel').value.trim(), apiKey: $('#settingAiApiKey').value.trim() };
  if (!settings.baseUrl || !settings.model) { showToast('请填写模型接口和模型名称', 'error'); return false; }
  try { new URL(settings.baseUrl); } catch { showToast('模型接口地址无效', 'error'); return false; }
  localStorage.setItem(AI_SETTINGS_KEY, JSON.stringify({ baseUrl: settings.baseUrl, model: settings.model }));
  if (settings.apiKey) sessionStorage.setItem(AI_KEY_STORAGE, settings.apiKey); else sessionStorage.removeItem(AI_KEY_STORAGE);
  AppState.aiSettings = settings;
  showToast(settings.apiKey ? 'AI 设置已保存，本次会话可直接使用' : 'AI 设置已保存，请填写 API Key 后对话', 'success');
  return true;
}

function buildAiContext() {
  const activeTab = $('.tab.active')?.dataset.tab || 'connect';
  return {
    activeTab,
    ssh: { connected: AppState.connected, host: AppState.sshConfig.host || '', username: AppState.sshConfig.username || '', savedHosts: AppState.hosts.length },
    files: { directory: AppState.fileListDir || AppState.targetDir || '', count: AppState.fileList.length, names: AppState.fileList.slice(0, 20).map(file => file.name) },
    terminal: { sessions: TerminalTabs?.sessions?.length || 0, active: TerminalTabs?.active()?.cfg?.host || '' },
    capabilities: ['SSH 连接与主机列表', '本地/远程/OSS 文件上传', 'WebShell 多会话', '文件浏览与预览', '服务器监控', '操作审计日志', '软件下载安装'],
  };
}

function renderAiMessages() {
  const container = $('#aiMessages');
  container.innerHTML = AppState.aiMessages.map(message => `<div class="ai-message ${message.role}"><span>${message.role === 'assistant' ? 'AI' : '我'}</span><p>${escapeHtml(message.content).replace(/\n/g, '<br>')}</p></div>`).join('');
  container.scrollTop = container.scrollHeight;
}

function setAiOpen(open) { $('#aiAssistant').classList.toggle('open', open); $('#aiLauncher').classList.toggle('active', open); if (open) { $('#aiInput').focus(); renderAiMessages(); } }

async function sendAiMessage() {
  const input = $('#aiInput'); const content = input.value.trim(); const settings = AppState.aiSettings || getAiSettings();
  if (!content) return;
  if (!settings.apiKey) { showToast('请先在设置中填写 AI API Key', 'info'); switchTab('settings'); return; }
  AppState.aiMessages.push({ role: 'user', content }); input.value = ''; renderAiMessages();
  const sendButton = $('#btnSendAi'); sendButton.disabled = true; sendButton.textContent = '发送中';
  try { const data = await http.post('/api/ai/chat', { ...settings, messages: AppState.aiMessages, context: buildAiContext() }); AppState.aiMessages.push({ role: 'assistant', content: data.reply }); }
  catch (error) { AppState.aiMessages.push({ role: 'assistant', content: `请求失败：${error.message}` }); }
  finally { sendButton.disabled = false; sendButton.textContent = '发送'; renderAiMessages(); input.focus(); }
}

function initAiAssistant() {
  AppState.aiSettings = getAiSettings(); AppState.aiMessages = [{ role: 'assistant', content: '你好，我可以结合当前面板状态协助你检查连接、终端、文件、监控与日志。' }];
  $('#settingAiBaseUrl').value = AppState.aiSettings.baseUrl; $('#settingAiModel').value = AppState.aiSettings.model; $('#settingAiApiKey').value = AppState.aiSettings.apiKey;
  $('#aiLauncher').addEventListener('click', () => setAiOpen(!$('#aiAssistant').classList.contains('open')));
  $('#btnCloseAi').addEventListener('click', () => setAiOpen(false)); $('#btnSendAi').addEventListener('click', sendAiMessage);
  $('#aiInput').addEventListener('keydown', event => { if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); sendAiMessage(); } });
  $('#btnClearAi').addEventListener('click', () => { AppState.aiMessages = [{ role: 'assistant', content: '对话已清空。需要我帮你查看什么？' }]; renderAiMessages(); });
}
