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

const AI_PROVIDERS = APP_CONFIG.ai.providers;

function getAiProvider(id) { return AI_PROVIDERS.find(provider => provider.id === id) || AI_PROVIDERS[0]; }

function getAiSettings() {
  let stored = {};
  try { stored = JSON.parse(localStorage.getItem(AI_SETTINGS_KEY) || '{}') || {}; } catch { stored = {}; }
  const provider = getAiProvider(stored.provider || 'deepseek');
  return { provider: provider.id, baseUrl: stored.baseUrl || provider.baseUrl, model: stored.model || provider.models[0] || '', reasoning: Boolean(stored.reasoning), apiKey: sessionStorage.getItem(AI_KEY_STORAGE) || '' };
}

function renderAiModelPresets(providerId, selectedModel = '') {
  const provider = getAiProvider(providerId); const select = $('#settingAiModelPreset');
  select.innerHTML = provider.models.length ? provider.models.map(model => `<option value="${escapeHtml(model)}">${escapeHtml(model)}</option>`).join('') : '<option value="">手动填写</option>';
  if (selectedModel && provider.models.includes(selectedModel)) select.value = selectedModel;
  $('#aiVisionHint').textContent = provider.vision ? '当前服务商可选择视觉模型' : '当前服务商仅支持文本模型';
  const docs = $('#aiProviderDocs'); if (docs) { docs.href = provider.docs || '#'; docs.hidden = !provider.docs; }
}

function applyAiProvider(providerId, keepModel = false) {
  const provider = getAiProvider(providerId); renderAiModelPresets(provider.id, keepModel ? $('#settingAiModel').value.trim() : '');
  if (provider.id !== 'custom') $('#settingAiBaseUrl').value = provider.baseUrl;
  if (!keepModel && provider.models[0]) $('#settingAiModel').value = provider.models[0];
}

function saveAiSettings() {
  const settings = { provider: $('#settingAiProvider').value, baseUrl: $('#settingAiBaseUrl').value.trim().replace(/\/$/, ''), model: $('#settingAiModel').value.trim(), reasoning: $('#settingAiReasoning').checked, apiKey: $('#settingAiApiKey').value.trim() };
  if (!settings.baseUrl || !settings.model) { showToast('请填写模型接口和模型名称', 'error'); return false; }
  try { const url = new URL(settings.baseUrl); if (url.protocol !== 'https:') throw new Error('protocol'); } catch { showToast('模型接口必须是 HTTPS 地址', 'error'); return false; }
  localStorage.setItem(AI_SETTINGS_KEY, JSON.stringify({ provider: settings.provider, baseUrl: settings.baseUrl, model: settings.model, reasoning: settings.reasoning }));
  if (settings.apiKey) sessionStorage.setItem(AI_KEY_STORAGE, settings.apiKey); else sessionStorage.removeItem(AI_KEY_STORAGE);
  AppState.aiSettings = settings; updateAiProviderStatus();
  showToast(settings.apiKey ? 'AI 设置已保存，本次会话可直接使用' : 'AI 设置已保存，请填写 API Key 后对话', 'success');
  return true;
}

function updateAiProviderStatus() {
  const settings = AppState.aiSettings || getAiSettings(); const provider = getAiProvider(settings.provider);
  $('#aiProviderStatus').textContent = `${provider.label} · ${settings.model || '未选择模型'}${settings.reasoning ? ' · 深度思考' : ''}`;
  $('#btnAiReasoning').classList.toggle('active', Boolean(settings.reasoning));
}

function clearAiImage() { AppState.aiImage = null; $('#aiAttachment').hidden = true; $('#aiImageInput').value = ''; }

function handleAiImage(file) {
  if (!file) return;
  const allowed = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
  if (!allowed.includes(file.type)) return showToast('仅支持 PNG、JPG、WebP 或 GIF 图片', 'error');
  if (file.size > APP_CONFIG.ai.maxImageSize) return showToast('图片不能超过 3MB', 'error');
  const reader = new FileReader();
  reader.onload = () => { AppState.aiImage = { dataUrl: reader.result, name: file.name, type: file.type }; $('#aiImagePreview').src = reader.result; $('#aiImageName').textContent = file.name; $('#aiAttachment').hidden = false; };
  reader.onerror = () => showToast('图片读取失败', 'error'); reader.readAsDataURL(file);
}

function renderAiMessages() {
  const container = $('#aiMessages');
  container.innerHTML = AppState.aiMessages.map(message => `<div class="ai-message ${message.role}"><span>${message.role === 'assistant' ? 'AI' : '我'}</span><p>${message.imageName ? `<em>已附图片：${escapeHtml(message.imageName)}</em><br>` : ''}${escapeHtml(message.content).replace(/\n/g, '<br>')}</p></div>`).join('');
  container.scrollTop = container.scrollHeight;
}

async function sendAiMessage() {
  const input = $('#aiInput'); const content = input.value.trim(); const settings = AppState.aiSettings || getAiSettings(); const image = AppState.aiImage;
  if (!content && !image) return;
  if (!settings.apiKey) { showToast('请先在设置中填写 AI API Key', 'info'); switchTab('settings'); return; }
  if (image && !getAiProvider(settings.provider).vision) { showToast('当前服务商预设不支持图片识别，请切换视觉模型', 'error'); return; }
  AppState.aiMessages.push({ role: 'user', content: content || '请识别这张图片。', imageName: image?.name || '' }); input.value = ''; clearAiImage(); renderAiMessages();
  const sendButton = $('#btnSendAi'); sendButton.disabled = true; sendButton.textContent = settings.reasoning ? '思考中' : '发送中';
  try { const data = await http.post('/api/ai/chat', { ...settings, messages: AppState.aiMessages, image: image?.dataUrl || '', context: buildAiContext() }); AppState.aiMessages.push({ role: 'assistant', content: data.reply }); }
  catch (error) { AppState.aiMessages.push({ role: 'assistant', content: `请求失败：${error.message}` }); }
  finally { sendButton.disabled = false; sendButton.textContent = '发送'; renderAiMessages(); input.focus(); }
}

function initAiAssistant() {
  AppState.aiSettings = getAiSettings(); AppState.aiMessages = [{ role: 'assistant', content: '你好，我可以结合当前面板状态协助你检查连接、终端、文件、监控与日志。' }];
  $('#settingAiProvider').innerHTML = AI_PROVIDERS.map(provider => `<option value="${escapeHtml(provider.id)}">${escapeHtml(provider.label)}</option>`).join('');
  $('#settingAiProvider').value = AppState.aiSettings.provider; renderAiModelPresets(AppState.aiSettings.provider, AppState.aiSettings.model);
  $('#settingAiBaseUrl').value = AppState.aiSettings.baseUrl; $('#settingAiModel').value = AppState.aiSettings.model; $('#settingAiApiKey').value = AppState.aiSettings.apiKey; $('#settingAiReasoning').checked = AppState.aiSettings.reasoning;
  $('#settingAiProvider').addEventListener('change', event => applyAiProvider(event.target.value));
  $('#settingAiModelPreset').addEventListener('change', event => { if (event.target.value) $('#settingAiModel').value = event.target.value; });
  $('#aiLauncher').addEventListener('click', () => setAiOpen(!$('#aiAssistant').classList.contains('open')));
  $('#btnCloseAi').addEventListener('click', () => setAiOpen(false)); $('#btnSendAi').addEventListener('click', sendAiMessage);
  $('#btnAiReasoning').addEventListener('click', () => { AppState.aiSettings.reasoning = !AppState.aiSettings.reasoning; $('#settingAiReasoning').checked = AppState.aiSettings.reasoning; updateAiProviderStatus(); });
  $('#settingAiReasoning').addEventListener('change', event => { AppState.aiSettings.reasoning = event.target.checked; updateAiProviderStatus(); });
  $('#aiImageInput').addEventListener('change', event => handleAiImage(event.target.files[0])); $('#btnRemoveAiImage').addEventListener('click', clearAiImage);
  $('#aiInput').addEventListener('keydown', event => { if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); sendAiMessage(); } });
  $('#btnClearAi').addEventListener('click', () => { AppState.aiMessages = [{ role: 'assistant', content: '对话已清空。需要我帮你查看什么？' }]; clearAiImage(); renderAiMessages(); });
  $('#aiSuggestions').querySelectorAll('[data-ai-prompt]').forEach(button => button.addEventListener('click', () => { $('#aiInput').value = button.dataset.aiPrompt; $('#aiInput').focus(); }));
  updateAiProviderStatus();
}
