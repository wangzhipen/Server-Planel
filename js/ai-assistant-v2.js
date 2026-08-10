/**
 * Streaming AI workbench with provider presets, reasoning status and transient image attachments.
 */
const AI_V2_SETTINGS_KEY = 'panel_ai_settings';
const AI_V2_KEY_STORAGE = 'panel_ai_api_key';

function aiV2Provider(id) { return APP_CONFIG.ai.providers.find(item => item.id === id) || APP_CONFIG.ai.providers[0]; }
function aiV2PersistSettings(settings) { localStorage.setItem(AI_V2_SETTINGS_KEY, JSON.stringify({ provider: settings.provider, baseUrl: settings.baseUrl, model: settings.model, reasoning: Boolean(settings.reasoning) })); }
function aiV2Settings() {
  let saved = {}; try { saved = JSON.parse(localStorage.getItem(AI_V2_SETTINGS_KEY) || '{}') || {}; } catch { saved = {}; }
  const provider = aiV2Provider(saved.provider || 'deepseek');
  return { provider: provider.id, baseUrl: saved.baseUrl || provider.baseUrl, model: saved.model || provider.models[0], reasoning: Boolean(saved.reasoning), apiKey: sessionStorage.getItem(AI_V2_KEY_STORAGE) || '' };
}
function aiV2UpdateProviderStatus() {
  const settings = AppState.aiSettings || aiV2Settings(); const provider = aiV2Provider(settings.provider);
  $('#aiProviderStatus').textContent = `${provider.label} / ${settings.model}${settings.reasoning ? ' / 深度思考' : ''}`;
  $('#btnAiReasoning').classList.toggle('active', Boolean(settings.reasoning));
}
function aiV2RenderQuickModels() {
  const settings = AppState.aiSettings || aiV2Settings(); const select = $('#aiQuickModel'); const provider = aiV2Provider(settings.provider);
  const models = Array.from(new Set([settings.model, ...provider.models].filter(Boolean)));
  select.innerHTML = models.map(model => `<option value="${escapeHtml(model)}">${escapeHtml(model)}</option>`).join('');
  select.value = settings.model;
}
function aiV2SelectQuickModel(model) {
  const settings = AppState.aiSettings || aiV2Settings(); if (!model || model === settings.model) return;
  settings.model = model; AppState.aiSettings = settings; $('#settingAiModel').value = model;
  if (Array.from($('#settingAiModelPreset').options).some(option => option.value === model)) $('#settingAiModelPreset').value = model;
  aiV2PersistSettings(settings); aiV2UpdateProviderStatus(); showToast(`当前模型：${model}`, 'info');
}
function aiV2RenderPresets(id, selected = '') {
  const provider = aiV2Provider(id); const preset = $('#settingAiModelPreset');
  preset.innerHTML = provider.models.map(model => `<option value="${escapeHtml(model)}">${escapeHtml(model)}</option>`).join('') || '<option value="">手动填写</option>';
  if (provider.models.includes(selected)) preset.value = selected;
  $('#aiVisionHint').textContent = provider.vision ? '可调用图片识别模型' : '当前预设为文本模型';
}
function aiV2ApplyProvider(id, keepModel = false) {
  const provider = aiV2Provider(id); aiV2RenderPresets(id, keepModel ? $('#settingAiModel').value : '');
  if (provider.id !== 'custom') $('#settingAiBaseUrl').value = provider.baseUrl;
  if (!keepModel) $('#settingAiModel').value = provider.models[0] || '';
}
function saveAiSettingsV2() {
  const settings = { provider: $('#settingAiProvider').value, baseUrl: $('#settingAiBaseUrl').value.trim().replace(/\/$/, ''), model: $('#settingAiModel').value.trim(), reasoning: $('#settingAiReasoning').checked, apiKey: $('#settingAiApiKey').value.trim() };
  if (!settings.baseUrl || !settings.model) { showToast('请填写模型接口和模型名称', 'error'); return false; }
  try { if (new URL(settings.baseUrl).protocol !== 'https:') throw new Error('https'); } catch { showToast('模型接口必须是 HTTPS 地址', 'error'); return false; }
  aiV2PersistSettings(settings);
  if (settings.apiKey) sessionStorage.setItem(AI_V2_KEY_STORAGE, settings.apiKey); else sessionStorage.removeItem(AI_V2_KEY_STORAGE);
  AppState.aiSettings = settings; aiV2UpdateProviderStatus(); aiV2RenderQuickModels(); showToast('AI 设置已保存', 'success'); return true;
}
function aiV2ClearImage() { AppState.aiImage = null; $('#aiAttachment').hidden = true; $('#aiImageInput').value = ''; $('#aiImagePreview').removeAttribute('src'); }
function aiV2ReadImage(file) {
  if (!file) return; const types = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
  if (!types.includes(file.type)) return showToast('仅支持 PNG、JPG、WebP、GIF 图片', 'error');
  if (file.size > APP_CONFIG.ai.maxImageSize) return showToast('图片不能超过 3MB', 'error');
  const reader = new FileReader(); reader.onload = () => { AppState.aiImage = { name: file.name, dataUrl: reader.result }; $('#aiImagePreview').src = reader.result; $('#aiImageName').textContent = file.name; $('#aiAttachment').hidden = false; }; reader.onerror = () => showToast('图片读取失败', 'error'); reader.readAsDataURL(file);
}
function aiV2RenderMessages() {
  $('#aiMessages').innerHTML = AppState.aiMessages.map(message => `<article class="ai-message ${message.role} ${message.streaming ? 'streaming' : ''}">${message.thinking ? `<div class="ai-thinking-card"><span class="ai-thinking-icon">◌</span><div><strong>${message.streaming ? '深度思考中' : '思考过程已完成'}</strong><small>来源：reasoningContent · 仅显示状态</small></div><b>›</b></div>` : ''}<div class="ai-message-meta">${message.role === 'assistant' ? '✦ AI 助手' : '我'}${message.reasoning ? '<span class="ai-thinking-state">◌ 深度思考中</span>' : ''}</div><div class="ai-message-content">${message.imageName ? `<span class="ai-image-note">🖼 ${escapeHtml(message.imageName)}</span>` : ''}${escapeHtml(message.content || (message.streaming ? '正在连接模型...' : '')).replace(/\n/g, '<br>')}</div></article>`).join('');
  const box = $('#aiMessages'); box.scrollTop = box.scrollHeight;
}
function aiV2Open(open) { $('#aiAssistant').classList.toggle('open', open); $('#aiLauncher').classList.toggle('active', open); if (open) { aiV2RenderMessages(); $('#aiInput').focus(); } }
function aiV2ExtractStreamPart(item) {
  const choice = item?.choices?.[0] || {};
  const delta = choice.delta || {};
  const message = choice.message || {};
  const reasoning = delta.reasoning_content || delta.reasoning || message.reasoning_content || message.reasoning || item?.reasoning_content || item?.reasoning || '';
  const content = delta.content || message.content || choice.text || item?.content || item?.text || '';
  return { reasoning: typeof reasoning === 'string' ? reasoning : '', content: typeof content === 'string' ? content : '' };
}
function aiV2ProcessStreamRecord(record, onDelta, onThinking) {
  const data = String(record || '').trim().replace(/^data:\s*/m, '');
  if (!data || data === '[DONE]') return;
  try {
    const part = aiV2ExtractStreamPart(JSON.parse(data));
    if (part.reasoning) onThinking(part.reasoning);
    if (part.content) onDelta(part.content);
  } catch { /* Upstream keepalive and incomplete records do not contain user-visible output. */ }
}
async function aiV2Stream(payload, onDelta, onThinking) {
  const controller = new AbortController(); const timer = setTimeout(() => controller.abort(), 70000);
  try {
    const response = await fetch(getApiUrl('/api/ai/chat'), { method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${AppState.token}` }, body: JSON.stringify({ ...payload, stream: true }), signal: controller.signal });
    if (response.status === 401) { clearAuthState(); throw new Error('登录已失效，请重新登录'); }
    if (!response.ok || !response.body) { const body = await response.json().catch(() => ({})); throw new Error(body.message || `请求失败 (${response.status})`); }
    const reader = response.body.getReader(); const decoder = new TextDecoder(); let buffer = '';
    const consume = force => {
      const records = buffer.split(/\r?\n\r?\n/);
      buffer = force ? '' : records.pop();
      records.forEach(record => aiV2ProcessStreamRecord(record, onDelta, onThinking));
      if (force && buffer.trim()) aiV2ProcessStreamRecord(buffer, onDelta, onThinking);
    };
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      consume(false);
      // Some OpenAI-compatible gateways emit one JSON object per line rather than SSE events.
      if (/^(?:data:\s*)?\{/.test(buffer.trim()) && buffer.includes('\n')) {
        const lines = buffer.split(/\r?\n/); buffer = lines.pop();
        lines.forEach(line => aiV2ProcessStreamRecord(line, onDelta, onThinking));
      }
    }
    buffer += decoder.decode(); consume(true);
  } finally { clearTimeout(timer); }
}
function aiV2CurrentFormSettings() {
  return { provider: $('#settingAiProvider').value, baseUrl: $('#settingAiBaseUrl').value.trim().replace(/\/$/, ''), model: $('#settingAiModel').value.trim(), reasoning: $('#settingAiReasoning').checked, apiKey: $('#settingAiApiKey').value.trim() };
}
async function testAiConnection() {
  const settings = aiV2CurrentFormSettings();
  if (!settings.apiKey || !settings.baseUrl || !settings.model) return showToast('请先填写模型接口、模型名称和 API Key', 'error');
  try { if (new URL(settings.baseUrl).protocol !== 'https:') throw new Error('模型接口必须是 HTTPS 地址'); } catch (error) { return showToast(error.message || '模型接口地址无效', 'error'); }
  const button = $('#btnTestAiConnection'); const original = button.textContent; let received = '';
  button.disabled = true; button.textContent = '⏳ 测试中';
  try {
    await aiV2Stream({ ...settings, messages: [{ role: 'user', content: 'Please reply with exactly OK.' }], context: { mode: 'connection-test' } }, part => { received += part; }, () => {});
    if (!received.trim()) throw new Error('模型响应成功，但未包含可显示文本；请检查所选模型是否支持 Chat Completions。');
    showToast(`模型连接成功：${received.trim().slice(0, 48)}`, 'success');
  } catch (error) { showToast(`模型连接失败：${error.message}`, 'error'); }
  finally { button.disabled = false; button.textContent = original; }
}
async function aiV2Send() {
  const input = $('#aiInput'); const content = input.value.trim(); const settings = AppState.aiSettings || aiV2Settings(); const image = AppState.aiImage;
  if (!content && !image) return; if (!settings.apiKey) { showToast('请先在设置中填写 AI API Key', 'info'); switchTab('settings'); return; }
  if (image && !aiV2Provider(settings.provider).vision) { showToast('当前服务商预设不支持图片识别', 'error'); return; }
  AppState.aiMessages.push({ role: 'user', content: content || '请识别这张图片。', imageName: image?.name || '' }); AppState.aiMessages.push({ role: 'assistant', content: '', streaming: true, reasoning: false }); input.value = ''; aiV2ClearImage(); aiV2RenderMessages();
  const reply = AppState.aiMessages[AppState.aiMessages.length - 1]; const send = $('#btnSendAi'); send.disabled = true; send.textContent = '✦ 生成中';
  try { await aiV2Stream({ ...settings, messages: AppState.aiMessages.filter(item => item.role === 'user' || !item.streaming), image: image?.dataUrl || '', context: buildAiContext() }, delta => { reply.content += delta; aiV2RenderMessages(); }, () => { reply.reasoning = true; reply.thinking = true; aiV2RenderMessages(); }); if (!reply.content) reply.content = '模型没有返回可显示内容。'; }
  catch (error) { reply.content = `请求失败：${error.message}`; }
  finally { reply.streaming = false; reply.reasoning = false; send.disabled = false; send.textContent = '➤ 发送'; aiV2RenderMessages(); input.focus(); }
}
function initAiAssistantV2() {
  AppState.aiSettings = aiV2Settings(); AppState.aiMessages = [{ role: 'assistant', content: '你好，我会结合当前面板状态协助你处理连接、终端、文件、监控和日志。' }];
  $('#settingAiProvider').innerHTML = APP_CONFIG.ai.providers.map(provider => `<option value="${escapeHtml(provider.id)}">${escapeHtml(provider.label)}</option>`).join(''); $('#settingAiProvider').value = AppState.aiSettings.provider;
  aiV2RenderPresets(AppState.aiSettings.provider, AppState.aiSettings.model); $('#settingAiBaseUrl').value = AppState.aiSettings.baseUrl; $('#settingAiModel').value = AppState.aiSettings.model; $('#settingAiApiKey').value = AppState.aiSettings.apiKey; $('#settingAiReasoning').checked = AppState.aiSettings.reasoning; aiV2RenderQuickModels();
  $('#settingAiProvider').addEventListener('change', event => aiV2ApplyProvider(event.target.value)); $('#settingAiModelPreset').addEventListener('change', event => { $('#settingAiModel').value = event.target.value; }); $('#aiQuickModel').addEventListener('change', event => aiV2SelectQuickModel(event.target.value)); $('#btnTestAiConnection').addEventListener('click', testAiConnection);
  $('#aiLauncher').addEventListener('click', () => aiV2Open(!$('#aiAssistant').classList.contains('open'))); $('#btnCloseAi').addEventListener('click', () => aiV2Open(false)); $('#btnSendAi').addEventListener('click', aiV2Send);
  $('#btnAiReasoning').addEventListener('click', () => { AppState.aiSettings.reasoning = !AppState.aiSettings.reasoning; $('#settingAiReasoning').checked = AppState.aiSettings.reasoning; aiV2UpdateProviderStatus(); }); $('#settingAiReasoning').addEventListener('change', event => { AppState.aiSettings.reasoning = event.target.checked; aiV2UpdateProviderStatus(); });
  $('#aiImageInput').addEventListener('change', event => aiV2ReadImage(event.target.files[0])); $('#btnRemoveAiImage').addEventListener('click', aiV2ClearImage); $('#btnClearAi').addEventListener('click', () => { AppState.aiMessages = [{ role: 'assistant', content: '对话已清空。需要我协助什么？' }]; aiV2ClearImage(); aiV2RenderMessages(); });
  $('#aiInput').addEventListener('keydown', event => { if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); aiV2Send(); } }); $('#aiSuggestions').querySelectorAll('[data-ai-prompt]').forEach(button => button.addEventListener('click', () => { $('#aiInput').value = button.dataset.aiPrompt; $('#aiInput').focus(); })); aiV2UpdateProviderStatus();
}
