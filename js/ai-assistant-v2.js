/**
 * Streaming AI workbench with provider presets, reasoning status and transient image attachments.
 */
const AI_V2_SETTINGS_KEY = 'panel_ai_settings';
const AI_V2_KEY_STORAGE = 'panel_ai_api_key';
const AI_V2_KEYS_STORAGE = 'panel_ai_api_keys';
const AI_V2_CUSTOM_PROVIDERS_KEY = 'panel_ai_custom_providers';
const AI_V2_PROVIDER_SETTINGS_KEY = 'panel_ai_provider_settings';
const aiV2RequestControllers = new Set();

function aiV2Slug(value) {
  const text = String(value || '').trim(); const ascii = text.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 36);
  return ascii || Array.from(text).map(char => char.codePointAt(0).toString(36)).join('-').slice(0, 36);
}
function aiV2CustomProviderId(label, baseUrl) {
  const source = `${label}|${baseUrl}`; let hash = 0;
  for (const char of source) hash = ((hash * 31) + char.codePointAt(0)) | 0;
  return `custom-${aiV2Slug(label) || 'provider'}-${(hash >>> 0).toString(36)}`;
}
function aiV2ValidateBaseUrl(baseUrl) { try { const url = new URL(String(baseUrl || '').trim()); return url.protocol === 'https:' && !url.username && !url.password && !url.search && !url.hash ? url.toString().replace(/\/$/, '') : ''; } catch { return ''; } }
function aiV2GetApiKey(providerId) { return AISecretStore?.get?.(providerId) || ''; }
function aiV2SetApiKey(providerId, value) { return AISecretStore?.set?.(providerId, value) || ''; }
function aiV2MigrateLegacyKey(providerId) { return aiV2GetApiKey(providerId); }
function aiV2CustomProviders() {
  let items = []; try { items = JSON.parse(localStorage.getItem(AI_V2_CUSTOM_PROVIDERS_KEY) || '[]'); } catch { items = []; }
  if (!Array.isArray(items)) return [];
  return items.map((item, index) => {
    const label = String(item?.label || '').trim().slice(0, 48); const baseUrl = aiV2ValidateBaseUrl(item?.baseUrl);
    const models = Array.from(new Set((Array.isArray(item?.models) ? item.models : []).map(model => String(model || '').trim().slice(0, 96)).filter(Boolean)));
    const hasVisionModels = Array.isArray(item?.visionModels);
    const visionModels = Array.from(new Set((hasVisionModels ? item.visionModels : []).map(model => String(model || '').trim()).filter(model => models.includes(model))));
    const normalized = label && baseUrl && models.length ? { id: item?.id || aiV2CustomProviderId(label, baseUrl) || `custom-provider-${index + 1}`, label, baseUrl, models, vision: Boolean(item.vision), custom: true } : null;
    if (normalized && hasVisionModels) normalized.visionModels = visionModels;
    return normalized;
  }).filter(Boolean);
}
function aiV2AllProviders() { return [...APP_CONFIG.ai.providers, ...aiV2CustomProviders()]; }
function aiV2Provider(id) { return aiV2AllProviders().find(item => item.id === id) || APP_CONFIG.ai.providers[0]; }
function aiV2ModelSupportsVision(provider, model) {
  const selectedModel = String(model || '').trim();
  if (Array.isArray(provider?.visionModels)) return provider.visionModels.includes(selectedModel);
  return Boolean(provider?.vision);
}
function aiV2VisionLabel(provider, model) { return aiV2ModelSupportsVision(provider, model) ? '视觉模型，可上传图片' : '文本模型，不支持图片识别'; }
function aiV2PersistCustomProviders(providers) { localStorage.setItem(AI_V2_CUSTOM_PROVIDERS_KEY, JSON.stringify(providers.map(provider => ({ id: provider.id, label: provider.label, baseUrl: provider.baseUrl, models: provider.models, vision: Boolean(provider.vision), visionModels: Array.isArray(provider.visionModels) ? provider.visionModels : provider.vision ? provider.models : [] })))); }
function aiV2RenderProviderOptions(selected) {
  const select = $('#settingAiProvider'); const providers = aiV2AllProviders();
  select.innerHTML = providers.map(provider => `<option value="${escapeHtml(provider.id)}">${escapeHtml(provider.custom ? `自定义 · ${provider.label}` : provider.label)}</option>`).join('');
  select.value = providers.some(provider => provider.id === selected) ? selected : providers[0].id;
}
function aiV2RenderCustomProviders() {
  const list = $('#aiCustomProviderList'); const providers = aiV2CustomProviders();
  list.innerHTML = providers.length ? providers.map(provider => { const visionCount = provider.models.filter(model => aiV2ModelSupportsVision(provider, model)).length; const capability = visionCount === provider.models.length ? '支持图片识别' : visionCount ? '部分模型支持图片识别' : '文本模型'; return `<article class="ai-custom-provider" data-provider-id="${escapeHtml(provider.id)}"><div class="ai-custom-provider-main"><strong>${escapeHtml(provider.label)}</strong><span>${escapeHtml(provider.baseUrl)}</span><small>${capability}</small></div><div class="ai-custom-models">${provider.models.map(model => `<div class="ai-custom-model"><span>${escapeHtml(model)}${aiV2ModelSupportsVision(provider, model) ? ' · 视觉' : ''}</span><div><span class="ai-custom-test-status" data-test-provider="${escapeHtml(provider.id)}" data-test-model="${escapeHtml(model)}">待测试</span><button class="btn btn-secondary btn-sm" type="button" data-test-custom-provider="${escapeHtml(provider.id)}" data-test-custom-model="${escapeHtml(model)}">测试</button></div></div>`).join('')}</div></article>`; }).join('') : '<p class="ai-custom-empty">尚未添加自定义服务商。添加后会自动出现在服务商和模型选择器中。</p>';
}
function aiV2MountCustomProviderForm() {
  const divider = $('.ai-custom-divider'); const actions = $('#btnTestAiConnection').closest('.settings-actions');
  if (!divider || !actions || $('#aiCustomProviderArea')) return;
  const area = document.createElement('section'); area.className = 'ai-inline-custom'; area.id = 'aiCustomProviderArea'; area.hidden = true;
  let node = divider;
  for (let index = 0; node && index < 4; index += 1) { const next = node.nextElementSibling; area.append(node); node = next; }
  actions.after(area);
  const select = $('#settingAiProvider'); const picker = document.createElement('div'); picker.className = 'ai-provider-picker'; select.before(picker); picker.append(select);
  const button = document.createElement('button');
  button.className = 'btn btn-secondary btn-sm ai-provider-add'; button.id = 'btnToggleAiCustomProvider'; button.type = 'button'; button.title = '添加自定义服务商'; button.setAttribute('aria-label', '添加自定义服务商'); button.textContent = '+';
  picker.append(button); button.addEventListener('click', () => { area.hidden = !area.hidden; button.classList.toggle('active', !area.hidden); if (!area.hidden) $('#settingAiCustomProviderName').focus(); });
}
function aiV2ProviderProfiles() { try { const profiles = JSON.parse(localStorage.getItem(AI_V2_PROVIDER_SETTINGS_KEY) || '{}'); return profiles && typeof profiles === 'object' && !Array.isArray(profiles) ? profiles : {}; } catch { return {}; } }
function aiV2PersistProviderProfile(settings) {
  const baseUrl = aiV2ValidateBaseUrl(settings?.baseUrl); const model = String(settings?.model || '').trim();
  if (!settings?.provider || !baseUrl || !model) return;
  const profiles = aiV2ProviderProfiles(); profiles[settings.provider] = { baseUrl, model, reasoning: Boolean(settings.reasoning) };
  localStorage.setItem(AI_V2_PROVIDER_SETTINGS_KEY, JSON.stringify(profiles));
}
function aiV2Profile(provider) { return aiV2ProviderProfiles()[provider.id] || {}; }
function aiV2PersistSettings(settings) { aiV2PersistProviderProfile(settings); localStorage.setItem(AI_V2_SETTINGS_KEY, JSON.stringify({ provider: settings.provider, baseUrl: settings.baseUrl, model: settings.model, reasoning: Boolean(settings.reasoning) })); }
function aiV2Settings() {
  let saved = {}; try { saved = JSON.parse(localStorage.getItem(AI_V2_SETTINGS_KEY) || '{}') || {}; } catch { saved = {}; }
  const remote = globalThis.AIConfigStore?.get?.() || {};
  saved = { ...saved, provider: remote.providerId || saved.provider, baseUrl: remote.baseUrl || saved.baseUrl, model: remote.model || saved.model, capabilities: remote.capabilities || saved.capabilities };
  const provider = aiV2Provider(saved.provider || 'deepseek');
  const profile = aiV2Profile(provider);
  aiV2MigrateLegacyKey(provider.id);
  return { provider: provider.id, baseUrl: profile.baseUrl || saved.baseUrl || provider.baseUrl, model: profile.model || saved.model || provider.models[0], reasoning: profile.model ? Boolean(profile.reasoning) : Boolean(saved.reasoning), apiKey: aiV2GetApiKey(provider.id) };
}
function aiV2UpdateProviderStatus() {
  const settings = AppState.aiSettings || aiV2Settings(); const provider = aiV2Provider(settings.provider);
  $('#aiProviderStatus').textContent = `${provider.label} / ${settings.model}${aiV2ModelSupportsVision(provider, settings.model) ? ' / 视觉' : ''}${settings.reasoning ? ' / 深度思考' : ''}`;
  const keyStatus = $('#aiApiKeyStatus'); if (keyStatus) keyStatus.textContent = settings.apiKey ? 'API Key：已在当前会话配置' : '当前浏览器会话尚未配置该服务商 API Key。';
  $('#btnAiReasoning').classList.toggle('active', Boolean(settings.reasoning));
  const attachment = $('#aiImageInput').closest('label'); const supportsVision = aiV2ModelSupportsVision(provider, settings.model);
  attachment.classList.toggle('is-unavailable', !supportsVision); attachment.title = supportsVision ? '上传待识别图片' : '当前模型不支持图片识别';
}
function aiV2RenderQuickModels() {
  const settings = AppState.aiSettings || aiV2Settings(); const select = $('#aiQuickModel'); const provider = aiV2Provider(settings.provider);
  const models = Array.from(new Set([settings.model, ...provider.models].filter(Boolean)));
  select.innerHTML = models.map(model => `<option value="${escapeHtml(model)}">${aiV2ModelSupportsVision(provider, model) ? '视觉 · ' : ''}${escapeHtml(model)}</option>`).join('');
  select.value = settings.model;
}
function aiV2SelectQuickModel(model) {
  const settings = AppState.aiSettings || aiV2Settings(); if (!model || model === settings.model) return;
  settings.model = model; AppState.aiSettings = settings; $('#settingAiModel').value = model;
  if (Array.from($('#settingAiModelPreset').options).some(option => option.value === model)) $('#settingAiModelPreset').value = model;
  aiV2PersistSettings(settings); aiV2RenderPresets(settings.provider, model); aiV2UpdateProviderStatus(); showToast(`当前模型：${model}`, 'info');
}
function aiV2RenderPresets(id, selected = '') {
  const provider = aiV2Provider(id); const preset = $('#settingAiModelPreset');
  preset.innerHTML = provider.models.map(model => `<option value="${escapeHtml(model)}">${escapeHtml(model)}</option>`).join('') || '<option value="">手动填写</option>';
  if (provider.models.includes(selected)) preset.value = selected;
  $('#aiVisionHint').textContent = aiV2VisionLabel(provider, selected || provider.models[0]);
}
function aiV2RememberActiveProvider() {
  const active = AppState.aiSettings?.provider;
  if (!active) return;
  aiV2PersistProviderProfile({ provider: active, baseUrl: $('#settingAiBaseUrl').value, model: $('#settingAiModel').value, reasoning: $('#settingAiReasoning').checked });
}
function aiV2ApplyProvider(id, keepModel = false) {
  aiV2RememberActiveProvider();
  const provider = aiV2Provider(id); const profile = aiV2Profile(provider);
  const model = keepModel ? $('#settingAiModel').value : (profile.model || provider.models[0] || '');
  aiV2RenderPresets(id, model); $('#settingAiBaseUrl').value = profile.baseUrl || provider.baseUrl;
  $('#settingAiModel').value = model; $('#settingAiReasoning').checked = Boolean(profile.reasoning);
  const settings = { provider: provider.id, baseUrl: $('#settingAiBaseUrl').value, model, reasoning: $('#settingAiReasoning').checked, apiKey: aiV2GetApiKey(provider.id) };
  AppState.aiSettings = settings; $('#settingAiApiKey').value = settings.apiKey; aiV2RenderQuickModels(); aiV2UpdateProviderStatus();
}
function saveAiSettingsV2() {
  const providerId = $('#settingAiProvider').value;
  aiV2SetApiKey(providerId, $('#settingAiApiKey').value);
  const settings = { provider: providerId, baseUrl: aiV2ValidateBaseUrl($('#settingAiBaseUrl').value), model: $('#settingAiModel').value.trim(), reasoning: $('#settingAiReasoning').checked, apiKey: aiV2GetApiKey(providerId) };
  if (!settings.baseUrl || !settings.model) { showToast('请填写模型接口和模型名称', 'error'); return false; }
  try { if (new URL(settings.baseUrl).protocol !== 'https:') throw new Error('https'); } catch { showToast('模型接口必须是 HTTPS 地址', 'error'); return false; }
  aiV2PersistSettings(settings);
  aiV2SetApiKey(settings.provider, settings.apiKey);
  AIConfigStore?.save?.({ providerId: settings.provider, providerName: aiV2Provider(settings.provider).label, baseUrl: settings.baseUrl, model: settings.model, capabilities: { vision: aiV2ModelSupportsVision(aiV2Provider(settings.provider), settings.model), reasoning: settings.reasoning, streaming: true } }).catch(error => showToast(`AI config save failed: ${error.message}`, 'error'));
  AppState.aiSettings = settings; aiV2RenderPresets(settings.provider, settings.model); aiV2UpdateProviderStatus(); aiV2RenderQuickModels(); showToast('AI 设置已保存', 'success'); return true;
}
function aiV2ClearImage() { AppState.aiImage = null; $('#aiAttachment').hidden = true; $('#aiImageInput').value = ''; $('#aiImagePreview').removeAttribute('src'); }
function aiV2ReadImage(file) {
  if (!file) return; const types = ['image/png', 'image/jpeg', 'image/webp', 'image/gif'];
  if (!types.includes(file.type)) return showToast('仅支持 PNG、JPG、WebP、GIF 图片', 'error');
  if (file.size > APP_CONFIG.ai.maxImageSize) return showToast('图片不能超过 3MB', 'error');
  const reader = new FileReader(); reader.onload = () => { AppState.aiImage = { name: file.name, dataUrl: reader.result }; $('#aiImagePreview').src = reader.result; $('#aiImageName').textContent = file.name; $('#aiAttachment').hidden = false; }; reader.onerror = () => showToast('图片读取失败', 'error'); reader.readAsDataURL(file);
}
function aiV2ReplyPlaceholder(message) {
  if (!message.streaming) return '';
  if (message.phase === 'connecting') return '正在建立首次模型连接…';
  if (message.phase === 'thinking') return '正在分析问题…';
  return '正在生成回复…';
}
function aiV2RenderMessages() {
  $('#aiMessages').innerHTML = AppState.aiMessages.map(message => `<article class="ai-message ${message.role} ${message.streaming ? 'streaming' : ''}">${message.thinking ? `<div class="ai-thinking-card"><span class="ai-thinking-icon">AI</span><div><strong>${message.streaming ? '深度思考中' : '思考过程已完成'}</strong><small>模型正在整理结论与可执行建议</small></div><b>›</b></div>` : ''}<div class="ai-message-meta">${message.role === 'assistant' ? 'AI 助手' : '我'}${message.reasoning ? '<span class="ai-thinking-state">深度思考中</span>' : ''}</div><div class="ai-message-content">${message.imageName ? `<span class="ai-image-note">图片：${escapeHtml(message.imageName)}</span>` : ''}${escapeHtml(message.content || aiV2ReplyPlaceholder(message)).replace(/\n/g, '<br>')}</div></article>`).join('');
  const box = $('#aiMessages'); box.scrollTop = box.scrollHeight;
}
const AI_LAUNCHER_POSITION_KEY = 'panel_ai_launcher_position';
const AI_ASSISTANT_POSITION_KEY = 'panel_ai_assistant_position';
const AiLauncherDrag = { pointerId: null, startX: 0, startY: 0, originX: 0, originY: 0, moved: false, suppressClick: false };
const AiAssistantDrag = { pointerId: null, startX: 0, startY: 0, originX: 0, originY: 0, moved: false };
function aiV2ClampLauncherPosition(x, y) {
  const launcher = $('#aiLauncher'); const margin = window.innerWidth <= 640 ? 10 : 12;
  return { x: Math.max(margin, Math.min(window.innerWidth - launcher.offsetWidth - margin, x)), y: Math.max(margin, Math.min(window.innerHeight - launcher.offsetHeight - margin, y)) };
}
function aiV2ClampAssistantPosition(x, y) {
  const assistant = $('#aiAssistant'); const margin = window.innerWidth <= 640 ? 10 : 12;
  const width = assistant.offsetWidth || Math.min(420, window.innerWidth - margin * 2);
  const height = assistant.offsetHeight || Math.min(620, window.innerHeight - margin * 2);
  return { x: Math.max(margin, Math.min(window.innerWidth - width - margin, x)), y: Math.max(margin, Math.min(window.innerHeight - height - margin, y)) };
}
function aiV2ReadAssistantPosition() {
  try {
    const point = JSON.parse(localStorage.getItem(AI_ASSISTANT_POSITION_KEY) || 'null');
    return Number.isFinite(point?.x) && Number.isFinite(point?.y) ? point : null;
  } catch { return null; }
}
function aiV2SetAssistantPosition(x, y, persist = false) {
  const assistant = $('#aiAssistant'); const point = aiV2ClampAssistantPosition(x, y);
  assistant.style.left = `${point.x}px`; assistant.style.top = `${point.y}px`; assistant.style.right = 'auto'; assistant.style.bottom = 'auto';
  if (persist) { try { localStorage.setItem(AI_ASSISTANT_POSITION_KEY, JSON.stringify(point)); } catch {} }
}
function aiV2PositionAssistant() {
  const launcher = $('#aiLauncher'); const assistant = $('#aiAssistant'); if (!launcher || !assistant) return;
  const saved = aiV2ReadAssistantPosition();
  if (saved) { aiV2SetAssistantPosition(saved.x, saved.y); return; }
  const button = launcher.getBoundingClientRect(); const gap = 10; const margin = 10;
  const bounds = assistant.getBoundingClientRect(); const width = bounds.width; const height = bounds.height;
  const openLeft = button.left + button.width / 2 > window.innerWidth / 2;
  const openUp = button.top + button.height / 2 > window.innerHeight / 2;
  const left = openLeft ? button.right - width : button.left;
  const top = openUp ? button.top - height - gap : button.bottom + gap;
  assistant.style.left = `${Math.max(margin, Math.min(window.innerWidth - width - margin, left))}px`;
  assistant.style.top = `${Math.max(margin, Math.min(window.innerHeight - height - margin, top))}px`;
  assistant.style.right = 'auto'; assistant.style.bottom = 'auto';
}

function aiV2SetLauncherPosition(x, y, persist = false) {
  const launcher = $('#aiLauncher'); const point = aiV2ClampLauncherPosition(x, y);
  launcher.style.left = `${point.x}px`; launcher.style.top = `${point.y}px`; launcher.style.right = 'auto'; launcher.style.bottom = 'auto';
  if (persist) { try { localStorage.setItem(AI_LAUNCHER_POSITION_KEY, JSON.stringify(point)); } catch {} }
  if ($('#aiAssistant').classList.contains('open')) aiV2PositionAssistant();
}
function aiV2RestoreLauncherPosition() {
  const launcher = $('#aiLauncher'); let point = null;
  try { point = JSON.parse(localStorage.getItem(AI_LAUNCHER_POSITION_KEY) || 'null'); } catch {}
  if (Number.isFinite(point?.x) && Number.isFinite(point?.y)) aiV2SetLauncherPosition(point.x, point.y);
  else { const rect = launcher.getBoundingClientRect(); aiV2SetLauncherPosition(rect.left, rect.top); }
}
function aiV2BindLauncherDrag() {
  const launcher = $('#aiLauncher');
  launcher.addEventListener('pointerdown', event => { if (event.button !== 0) return; const rect = launcher.getBoundingClientRect(); Object.assign(AiLauncherDrag, { pointerId: event.pointerId, startX: event.clientX, startY: event.clientY, originX: rect.left, originY: rect.top, moved: false, suppressClick: false }); launcher.setPointerCapture(event.pointerId); launcher.classList.add('dragging'); });
  launcher.addEventListener('pointermove', event => { if (AiLauncherDrag.pointerId !== event.pointerId) return; const dx = event.clientX - AiLauncherDrag.startX; const dy = event.clientY - AiLauncherDrag.startY; if (!AiLauncherDrag.moved && Math.hypot(dx, dy) < 6) return; AiLauncherDrag.moved = true; AiLauncherDrag.suppressClick = true; aiV2SetLauncherPosition(AiLauncherDrag.originX + dx, AiLauncherDrag.originY + dy); });
  const finish = event => { if (AiLauncherDrag.pointerId !== event.pointerId) return; if (launcher.hasPointerCapture(event.pointerId)) launcher.releasePointerCapture(event.pointerId); launcher.classList.remove('dragging'); AiLauncherDrag.pointerId = null; if (AiLauncherDrag.moved) { const rect = launcher.getBoundingClientRect(); aiV2SetLauncherPosition(rect.left, rect.top, true); } };
  launcher.addEventListener('pointerup', finish); launcher.addEventListener('pointercancel', finish);
  const clamp = () => { const rect = launcher.getBoundingClientRect(); aiV2SetLauncherPosition(rect.left, rect.top, true); };
  window.addEventListener('resize', clamp); window.addEventListener('orientationchange', clamp);
}
function aiV2BindAssistantDrag() {
  const assistant = $('#aiAssistant'); const handle = assistant.querySelector('.ai-workbench-header'); if (!handle) return;
  handle.addEventListener('pointerdown', event => {
    if (event.button !== undefined && event.button !== 0) return;
    if (event.target.closest('button, input, select, textarea, a, label')) return;
    const rect = assistant.getBoundingClientRect();
    Object.assign(AiAssistantDrag, { pointerId: event.pointerId, startX: event.clientX, startY: event.clientY, originX: rect.left, originY: rect.top, moved: false });
    event.preventDefault(); handle.setPointerCapture(event.pointerId); assistant.classList.add('dragging');
  });
  handle.addEventListener('pointermove', event => {
    if (AiAssistantDrag.pointerId !== event.pointerId) return;
    const dx = event.clientX - AiAssistantDrag.startX; const dy = event.clientY - AiAssistantDrag.startY;
    if (!AiAssistantDrag.moved && Math.hypot(dx, dy) < 6) return;
    AiAssistantDrag.moved = true; aiV2SetAssistantPosition(AiAssistantDrag.originX + dx, AiAssistantDrag.originY + dy);
  });
  const finish = event => {
    if (AiAssistantDrag.pointerId !== event.pointerId) return;
    const moved = AiAssistantDrag.moved; AiAssistantDrag.pointerId = null;
    if (event.type !== 'lostpointercapture' && handle.hasPointerCapture(event.pointerId)) handle.releasePointerCapture(event.pointerId);
    assistant.classList.remove('dragging');
    if (moved) { const rect = assistant.getBoundingClientRect(); aiV2SetAssistantPosition(rect.left, rect.top, true); }
  };
  handle.addEventListener('pointerup', finish); handle.addEventListener('pointercancel', finish); handle.addEventListener('lostpointercapture', finish);
}
function aiV2Open(open) { $('#aiAssistant').classList.toggle('open', open); $('#aiLauncher').classList.toggle('active', open); if (open) { aiV2PositionAssistant(); aiV2RenderMessages(); $('#aiInput').focus(); } }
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
function aiV2HasVisibleResponse(value) { return typeof value === 'string' && Boolean(value.trim()); }
async function aiV2Stream(payload, onDelta, onThinking, onConnected = () => {}) {
  const requestGeneration = AppState.authGeneration;
  const controller = new AbortController(); aiV2RequestControllers.add(controller);
  const timer = setTimeout(() => controller.abort(), 70000);
  let connectedNotified = false;
  const notifyVisibleResponse = content => {
    if (!connectedNotified && aiV2HasVisibleResponse(content)) { connectedNotified = true; onConnected(); }
    onDelta(content);
  };
  const ensureCurrentSession = () => {
    if (!AppState.isAuthenticated || requestGeneration !== AppState.authGeneration) {
      controller.abort();
      throw new Error('登录状态已失效');
    }
  };
  try {
    ensureCurrentSession();
    const response = await fetch(getApiUrl('/api/ai/chat'), { method: 'POST', headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${AppState.token}` }, body: JSON.stringify({ ...payload, stream: true }), signal: controller.signal });
    ensureCurrentSession();
    if (response.status === 401) { clearAuthState(); throw new Error('登录已失效，请重新登录'); }
    if (!response.ok || !response.body) { const body = await response.json().catch(() => ({})); throw new Error(body.message || `请求失败 (${response.status})`); }
    const reader = response.body.getReader(); const decoder = new TextDecoder(); let buffer = '';
    const consume = force => {
      const records = buffer.split(/\r?\n\r?\n/);
      buffer = force ? '' : records.pop();
      records.forEach(record => aiV2ProcessStreamRecord(record, notifyVisibleResponse, onThinking));
      if (force && buffer.trim()) aiV2ProcessStreamRecord(buffer, notifyVisibleResponse, onThinking);
    };
    while (true) {
      ensureCurrentSession();
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      consume(false);
      // Some OpenAI-compatible gateways emit one JSON object per line rather than SSE events.
      if (/^(?:data:\s*)?\{/.test(buffer.trim()) && buffer.includes('\n')) {
        const lines = buffer.split(/\r?\n/); buffer = lines.pop();
        lines.forEach(line => aiV2ProcessStreamRecord(line, notifyVisibleResponse, onThinking));
      }
    }
    ensureCurrentSession();
    buffer += decoder.decode(); consume(true);
  } finally {
    clearTimeout(timer);
    aiV2RequestControllers.delete(controller);
  }
}

function resetAiUserState() {
  aiV2RequestControllers.forEach(controller => controller.abort());
  aiV2RequestControllers.clear();
  AppState.aiUpstreamReady = false;
  AppState.aiImage = null;
  AppState.aiMessages = [{ role: 'assistant', content: '你好，我会结合当前面板状态协助你处理连接、终端、文件、监控和日志。' }];
  AppState.aiSettings = typeof aiV2Settings === 'function' ? aiV2Settings() : null;
  if (typeof aiV2ClearImage === 'function' && $('#aiAttachment')) aiV2ClearImage();
  if (typeof aiV2RenderMessages === 'function' && $('#aiMessages')) aiV2RenderMessages();
  const key = $('#settingAiApiKey'); if (key) key.value = '';
  if (AppState.aiSettings) {
    const provider = $('#settingAiProvider'); if (provider) { aiV2RenderProviderOptions(AppState.aiSettings.provider); provider.value = AppState.aiSettings.provider; }
    const baseUrl = $('#settingAiBaseUrl'); if (baseUrl) baseUrl.value = AppState.aiSettings.baseUrl;
    const model = $('#settingAiModel'); if (model) model.value = AppState.aiSettings.model;
    const reasoning = $('#settingAiReasoning'); if (reasoning) reasoning.checked = Boolean(AppState.aiSettings.reasoning);
    aiV2RenderPresets(AppState.aiSettings.provider, AppState.aiSettings.model);
    aiV2RenderQuickModels();
    aiV2UpdateProviderStatus();
  }
}
function aiV2CurrentFormSettings() {
  const provider = $('#settingAiProvider').value;
  return { provider, baseUrl: $('#settingAiBaseUrl').value.trim().replace(/\/$/, ''), model: $('#settingAiModel').value.trim(), reasoning: $('#settingAiReasoning').checked, apiKey: aiV2GetApiKey(provider) };
}
function aiV2SyncFormSettings() {
  AppState.aiSettings = aiV2CurrentFormSettings();
  aiV2RenderPresets(AppState.aiSettings.provider, AppState.aiSettings.model);
  aiV2RenderQuickModels();
  aiV2UpdateProviderStatus();
}
function aiV2CurrentCustomForm() {
  return { label: $('#settingAiCustomProviderName').value.trim(), baseUrl: aiV2ValidateBaseUrl($('#settingAiCustomBaseUrl').value), model: $('#settingAiCustomModel').value.trim(), vision: $('#settingAiCustomVision').checked };
}
function aiV2CustomFormSettings() {
  const custom = aiV2CurrentCustomForm();
  return { provider: aiV2CustomProviderId(custom.label, custom.baseUrl), baseUrl: custom.baseUrl, model: custom.model, reasoning: $('#settingAiReasoning').checked, apiKey: aiV2GetApiKey(aiV2CustomProviderId(custom.label, custom.baseUrl)), vision: custom.vision };
}
function aiV2SyncApiKeyInput() {
  const value = $('#settingAiApiKey')?.value || '';
  const providerId = $('#settingAiProvider')?.value;
  if (providerId) aiV2SetApiKey(providerId, value);
}
function aiV2SetCustomTestStatus(providerId, model, state, text) {
  const status = Array.from($$('[data-test-provider][data-test-model]')).find(item => item.dataset.testProvider === providerId && item.dataset.testModel === model);
  if (!status) return;
  status.className = `ai-custom-test-status ${state}`; status.textContent = text;
}
function aiV2AddCustomProvider() {
  const custom = aiV2CurrentCustomForm();
  const customId = aiV2CustomProviderId(custom.label, custom.baseUrl);
  const typedApiKey = $('#settingAiApiKey').value.trim();
  if (!custom.label || !custom.baseUrl || !custom.model) { showToast('请填写服务商名称、HTTPS 接口地址和模型名称', 'error'); return; }
  const providers = aiV2CustomProviders(); const id = customId;
  const existing = providers.find(provider => provider.id === id);
  if (existing) {
    existing.baseUrl = custom.baseUrl; const legacyVision = existing.vision && !Array.isArray(existing.visionModels); existing.vision = false; existing.visionModels = Array.isArray(existing.visionModels) ? existing.visionModels.filter(model => existing.models.includes(model)) : legacyVision ? [...existing.models] : [];
    if (!existing.models.includes(custom.model)) existing.models.push(custom.model);
    if (custom.vision && !existing.visionModels.includes(custom.model)) existing.visionModels.push(custom.model);
    if (!custom.vision) existing.visionModels = existing.visionModels.filter(model => model !== custom.model);
  } else providers.push({ id, label: custom.label, baseUrl: custom.baseUrl, models: [custom.model], vision: false, visionModels: custom.vision ? [custom.model] : [], custom: true });
  aiV2PersistCustomProviders(providers); aiV2RenderProviderOptions(id); aiV2ApplyProvider(id); aiV2RenderPresets(id, custom.model); $('#settingAiModel').value = custom.model; $('#settingAiModelPreset').value = custom.model; aiV2RenderCustomProviders();
  const settings = aiV2CurrentFormSettings(); settings.provider = id; settings.baseUrl = custom.baseUrl; settings.model = custom.model; settings.apiKey = typedApiKey || aiV2GetApiKey(id);
  aiV2SetApiKey(id, settings.apiKey);
  AppState.aiSettings = settings; aiV2PersistSettings(settings); aiV2RenderQuickModels(); aiV2UpdateProviderStatus();
  showToast(existing ? '自定义模型已添加到现有服务商' : '自定义服务商和模型已添加', 'success');
}
async function aiV2TestSettings(settings, button, providerId = '') {
  if (!settings.apiKey || !settings.baseUrl || !settings.model) throw new Error('请先填写模型接口、模型名称和 API Key');
  if (!aiV2ValidateBaseUrl(settings.baseUrl)) throw new Error('模型接口必须是 HTTPS 地址');
  const original = button?.textContent; let received = '';
  if (button) { button.disabled = true; button.textContent = '测试中'; }
  if (providerId) aiV2SetCustomTestStatus(providerId, settings.model, 'testing', '测试中');
  try {
    await aiV2Stream({ ...settings, messages: [{ role: 'user', content: 'Please reply with exactly OK.' }], context: { mode: 'connection-test' } }, part => { received += part; }, () => {});
    if (!received.trim()) throw new Error('模型响应成功，但未包含可显示文本；请确认模型支持 Chat Completions');
    if (providerId) aiV2SetCustomTestStatus(providerId, settings.model, 'success', '连接成功');
    return received.trim();
  } catch (error) { if (providerId) aiV2SetCustomTestStatus(providerId, settings.model, 'failed', '连接失败'); throw error; }
  finally { if (button) { button.disabled = false; button.textContent = original; } }
}
async function testAiCustomProvider() {
  const custom = aiV2CurrentCustomForm();
  if (custom.label && custom.baseUrl) aiV2SetApiKey(aiV2CustomProviderId(custom.label, custom.baseUrl), $('#settingAiApiKey').value);
  const settings = aiV2CustomFormSettings(); const button = $('#btnTestAiCustomProvider');
  try { const result = await aiV2TestSettings(settings, button); showToast(`自定义模型连接成功：${result.slice(0, 48)}`, 'success'); } catch (error) { showToast(`自定义模型连接失败：${error.message}`, 'error'); }
}
async function testAiSavedCustomProvider(providerId, model, button) {
  const provider = aiV2CustomProviders().find(item => item.id === providerId); if (!provider) return;
  const settings = { provider: provider.id, baseUrl: provider.baseUrl, model, reasoning: false, apiKey: aiV2GetApiKey(provider.id) };
  try { const result = await aiV2TestSettings(settings, button, providerId); showToast(`${provider.label} 连接成功：${result.slice(0, 48)}`, 'success'); } catch (error) { showToast(`${provider.label} 连接失败：${error.message}`, 'error'); }
}
async function testAiConnection() {
  const settings = aiV2CurrentFormSettings();
  try { const result = await aiV2TestSettings(settings, $('#btnTestAiConnection')); showToast(`模型连接成功：${result.slice(0, 48)}`, 'success'); }
  catch (error) { showToast(`模型连接失败：${error.message}`, 'error'); }
}
async function testAiConnectionLegacy() {
  const settings = aiV2CurrentFormSettings();
  if (!settings.apiKey || !settings.baseUrl || !settings.model) return showToast('请先填写模型接口、模型名称和 API Key', 'error');
  try { if (new URL(settings.baseUrl).protocol !== 'https:') throw new Error('模型接口必须是 HTTPS 地址'); } catch (error) { return showToast(error.message || '模型接口地址无效', 'error'); }
  const button = $('#btnTestAiConnection'); const original = button.textContent; let received = '';
  button.disabled = true; button.textContent = '测试中';
  try {
    await aiV2Stream({ ...settings, messages: [{ role: 'user', content: 'Please reply with exactly OK.' }], context: { mode: 'connection-test' } }, part => { received += part; }, () => {});
    if (!received.trim()) throw new Error('模型响应成功，但未包含可显示文本；请检查所选模型是否支持 Chat Completions。');
    showToast(`模型连接成功：${received.trim().slice(0, 48)}`, 'success');
  } catch (error) { showToast(`模型连接失败：${error.message}`, 'error'); }
  finally { button.disabled = false; button.textContent = original; }
}
function aiV2ContextRequest(action = '') { const page = $('.tab.active')?.dataset.tab || 'connect'; const hostId = AppState.activeHostId || ''; const range = typeof MonitorState !== 'undefined' && MonitorState.range ? MonitorState.range : '1h'; const include = action === 'audit_summary' ? ['audit'] : action === 'alert_analysis' ? ['alerts'] : action === 'monitor_analysis' ? ['monitoring'] : []; return { hostId, page, range, quickAction: action, include }; }
function aiV2UpdateContextSummary() { const request = aiV2ContextRequest(); AppState.aiContextRequest = request; const host = typeof HostStore !== 'undefined' ? HostStore.list().find(item => item.id === request.hostId) : null; const node = $('#aiContextSummary'); if (node) node.textContent = `${host?.name || '未选择主机'} · ${request.page} · ${request.range}`; }
async function aiV2RefreshUsage() { if (!AppState.isAuthenticated) return; try { const data = await http.get('/api/ai/usage/summary?range=24h'); const summary = data.summary || {}; const node = $('#aiUsageSummary'); if (node) node.textContent = `今日 ${summary.requests || 0} 次 · ${summary.successRate || 0}%`; } catch {} }
async function aiV2RefreshConversations() { if (!AppState.isAuthenticated) return; try { const data = await http.get('/api/ai/conversations?limit=50'); AppState.aiConversations = data.conversations || []; const select = $('#aiConversationSelect'); if (!select) return; select.innerHTML = '<option value="">临时对话</option>' + AppState.aiConversations.map(item => `<option value="${escapeHtml(item.id)}">${escapeHtml(item.title)}</option>`).join(''); select.value = AppState.aiConversationId || ''; await aiV2RefreshUsage(); } catch {} }
async function aiV2SelectConversation(id) { AppState.aiConversationId = String(id || ''); if (!id) { AppState.aiMessages = [{ role: 'assistant', content: '你好，我会结合当前面板上下文协助你进行只读运维分析。' }]; aiV2RenderMessages(); return; } try { const data = await http.get(`/api/ai/conversations/${encodeURIComponent(id)}?limit=100`); AppState.aiMessages = (data.messages || []).map(item => ({ role: item.role, content: item.content })); if (!AppState.aiMessages.length) AppState.aiMessages = [{ role: 'assistant', content: '对话已打开，可以继续提问。' }]; aiV2RenderMessages(); } catch (error) { showToast(error.message, 'error'); } }
async function aiV2CreateConversation() { try { const data = await http.post('/api/ai/conversations', { title: `运维分析 ${new Date().toLocaleTimeString('zh-CN', { hour: '2-digit', minute: '2-digit' })}`, defaultHostId: AppState.activeHostId || '' }); AppState.aiConversationId = data.conversation.id; await aiV2RefreshConversations(); $('#aiConversationSelect').value = AppState.aiConversationId; aiV2SelectConversation(AppState.aiConversationId); } catch (error) { showToast(error.message, 'error'); } }
function aiV2RenameConversation() { const id = AppState.aiConversationId; if (!id) return showToast('请先选择一个已保存的对话', 'info'); const current = AppState.aiConversations.find(item => item.id === id); showModal({ title: '重命名 AI 对话', message: '请输入新的对话名称。', type: 'input', inputValue: current?.title || '', onConfirm: async value => { const title = String(value || '').trim(); if (!title) return showToast('对话名称不能为空', 'error'); try { await http.patch(`/api/ai/conversations/${encodeURIComponent(id)}`, { title }); await aiV2RefreshConversations(); showToast('对话已重命名', 'success'); } catch (error) { showToast(error.message, 'error'); } } }); }
function aiV2DeleteConversation() { const id = AppState.aiConversationId; if (!id) return; showModal({ title: '删除 AI 对话', message: '将删除当前对话及消息记录，操作不可恢复。', type: 'danger', onConfirm: async () => { try { await http.delete(`/api/ai/conversations/${encodeURIComponent(id)}`); AppState.aiConversationId = ''; await aiV2RefreshConversations(); aiV2SelectConversation(''); showToast('对话已删除', 'success'); } catch (error) { showToast(error.message, 'error'); } } }); }
async function aiV2PreviewContext() { try { const request = aiV2ContextRequest(); const data = await http.post('/api/ai/context/preview', request); const preview = data.preview || {}; showModal({ title: '本次 AI 上下文', message: `页面：${request.page}\n主机：${request.hostId || '未选择'}\n预计字符：${preview.estimatedChars || 0}\n${preview.truncated ? '已按预算截断部分数据。' : '数据已按需加载。'}` }); } catch (error) { showToast(error.message, 'error'); } }
async function aiV2Send() {
  if (aiV2RequestControllers.size) { aiV2Stop(); return; }
  const input = $('#aiInput'); const content = input.value.trim(); const settings = AppState.aiSettings || aiV2Settings(); const image = AppState.aiImage;
  if (!content && !image) return; if (!settings.apiKey) { showToast('当前浏览器会话尚未配置该服务商 API Key。', 'info'); switchTab('settings'); return; }
  if (image && !aiV2ModelSupportsVision(aiV2Provider(settings.provider), settings.model)) { showToast(`当前模型 ${settings.model} 不支持图片识别，请切换视觉模型`, 'error'); return; }
  const requestGeneration = AppState.authGeneration;
  AppState.aiMessages.push({ role: 'user', content: content || '请识别这张图片。', imageName: image?.name || '' }); AppState.aiMessages.push({ role: 'assistant', content: '', streaming: true, reasoning: false, phase: AppState.aiUpstreamReady ? 'streaming' : 'connecting' }); input.value = ''; aiV2ClearImage(); aiV2RenderMessages();
  const reply = AppState.aiMessages[AppState.aiMessages.length - 1]; const send = $('#btnSendAi'); aiV2SetSendBusy(true);
  try { await aiV2Stream({ ...settings, conversationId: AppState.aiConversationId || undefined, contextRequest: aiV2ContextRequest(), messages: AppState.aiMessages.filter(item => item.role === 'user' || !item.streaming), image: image?.dataUrl || '' }, delta => { if (requestGeneration !== AppState.authGeneration || !AppState.isAuthenticated) return; reply.phase = 'streaming'; reply.content += delta; aiV2RenderMessages(); }, () => { if (requestGeneration !== AppState.authGeneration || !AppState.isAuthenticated) return; reply.phase = 'thinking'; reply.reasoning = true; reply.thinking = true; aiV2RenderMessages(); }, () => { if (requestGeneration !== AppState.authGeneration || !AppState.isAuthenticated) return; AppState.aiUpstreamReady = true; reply.phase = 'streaming'; aiV2RenderMessages(); }); if (requestGeneration === AppState.authGeneration && AppState.isAuthenticated && !reply.content) reply.content = '模型没有返回可显示内容。'; }
  catch (error) { if (requestGeneration === AppState.authGeneration && AppState.isAuthenticated) reply.content = error.name === 'AbortError' ? '已停止生成。' : `请求失败：${error.message}`; }
  finally { if (requestGeneration !== AppState.authGeneration || !AppState.isAuthenticated) return; reply.streaming = false; reply.reasoning = false; aiV2SetSendBusy(false); aiV2RenderMessages(); input.focus(); }
}
function aiV2Stop() { aiV2RequestControllers.forEach(controller => controller.abort()); }
function aiV2SetSendBusy(busy) {
  const send = $('#btnSendAi'); if (!send) return;
  send.classList.toggle('is-busy', busy);
  send.setAttribute('aria-label', busy ? '停止生成' : '发送消息');
  send.title = busy ? '停止生成' : '发送消息';
  const icon = send.querySelector('[data-ui-icon]'); if (icon) icon.dataset.uiIcon = busy ? 'stop' : 'bolt';
  const label = send.querySelector('span:last-child'); if (label) label.textContent = busy ? '停止' : '发送';
  hydrateUiIcons?.(send);
}
let aiWidgetInitialized = false;
function initAiAssistantV2() {
  if (aiWidgetInitialized) return;
  const required = ['#aiLauncher', '#aiAssistant', '#aiMessages', '#aiInput', '#btnSendAi'];
  if (required.some(selector => !$(selector))) throw new Error('AI assistant DOM is incomplete');
  aiWidgetInitialized = true;
  aiV2MountCustomProviderForm();
  AppState.aiUpstreamReady = false; AppState.aiSettings = aiV2Settings(); AppState.aiMessages = [{ role: 'assistant', content: '你好，我会结合当前面板状态协助你处理连接、终端、文件、监控和日志。' }];
  aiV2RenderProviderOptions(AppState.aiSettings.provider); aiV2RenderCustomProviders();
  aiV2RenderPresets(AppState.aiSettings.provider, AppState.aiSettings.model); $('#settingAiBaseUrl').value = AppState.aiSettings.baseUrl; $('#settingAiModel').value = AppState.aiSettings.model; $('#settingAiApiKey').value = AppState.aiSettings.apiKey; $('#settingAiReasoning').checked = AppState.aiSettings.reasoning; aiV2RenderQuickModels();
  hydrateUiIcons?.($('#aiAssistant'));
  $('#settingAiProvider').addEventListener('change', event => aiV2ApplyProvider(event.target.value)); $('#settingAiModelPreset').addEventListener('change', event => { $('#settingAiModel').value = event.target.value; aiV2SyncFormSettings(); }); $('#settingAiModel').addEventListener('input', aiV2SyncFormSettings); $('#settingAiBaseUrl').addEventListener('input', aiV2SyncFormSettings); $('#settingAiApiKey').addEventListener('input', () => { aiV2SyncApiKeyInput(); aiV2SyncFormSettings(); }); $('#aiQuickModel').addEventListener('change', event => aiV2SelectQuickModel(event.target.value)); $('#btnTestAiConnection').addEventListener('click', testAiConnection); $('#btnAddAiCustomProvider').addEventListener('click', aiV2AddCustomProvider); $('#btnTestAiCustomProvider').addEventListener('click', testAiCustomProvider); $('#aiCustomProviderList').addEventListener('click', event => { const button = event.target.closest('[data-test-custom-provider]'); if (button) testAiSavedCustomProvider(button.dataset.testCustomProvider, button.dataset.testCustomModel, button); });
  EventBus?.on?.('ai-config:changed', () => { const settings = aiV2Settings(); AppState.aiSettings = settings; const provider = $('#settingAiProvider'); if (provider) { aiV2RenderProviderOptions(settings.provider); provider.value = settings.provider; $('#settingAiBaseUrl').value = settings.baseUrl; $('#settingAiModel').value = settings.model; $('#settingAiApiKey').value = settings.apiKey; $('#settingAiReasoning').checked = settings.reasoning; aiV2RenderPresets(settings.provider, settings.model); aiV2RenderQuickModels(); aiV2UpdateProviderStatus(); } });
  AISecretStore?.onChange?.(({ providerId }) => { const current = $('#settingAiProvider')?.value; if (providerId !== current) return; const key = aiV2GetApiKey(providerId); if ($('#settingAiApiKey')) $('#settingAiApiKey').value = key; AppState.aiSettings = { ...(AppState.aiSettings || aiV2Settings()), apiKey: key }; aiV2UpdateProviderStatus(); });
  aiV2RestoreLauncherPosition(); aiV2BindLauncherDrag(); aiV2BindAssistantDrag();
  $('#aiLauncher').addEventListener('click', event => { if (AiLauncherDrag.suppressClick) { AiLauncherDrag.suppressClick = false; event.preventDefault(); return; } aiV2Open(!$('#aiAssistant').classList.contains('open')); aiV2UpdateContextSummary(); aiV2RefreshConversations(); }); $('#btnCloseAi').addEventListener('click', () => aiV2Open(false)); $('#btnSendAi').addEventListener('click', aiV2Send);
  $('#btnAiNewConversation')?.addEventListener('click', aiV2CreateConversation); $('#btnAiRenameConversation')?.addEventListener('click', aiV2RenameConversation); $('#btnAiDeleteConversation')?.addEventListener('click', aiV2DeleteConversation); $('#aiConversationSelect')?.addEventListener('change', event => aiV2SelectConversation(event.target.value)); $('#btnAiContextPreview')?.addEventListener('click', aiV2PreviewContext);
  $('#btnAiReasoning').addEventListener('click', () => { AppState.aiSettings.reasoning = !AppState.aiSettings.reasoning; $('#settingAiReasoning').checked = AppState.aiSettings.reasoning; aiV2UpdateProviderStatus(); }); $('#settingAiReasoning').addEventListener('change', event => { AppState.aiSettings.reasoning = event.target.checked; aiV2UpdateProviderStatus(); });
  $('#aiImageInput').addEventListener('change', event => aiV2ReadImage(event.target.files[0])); $('#btnRemoveAiImage').addEventListener('click', aiV2ClearImage); $('#btnClearAi').addEventListener('click', () => { AppState.aiMessages = [{ role: 'assistant', content: '对话已清空。需要我协助什么？' }]; aiV2ClearImage(); aiV2RenderMessages(); });
  $('#aiInput').addEventListener('keydown', event => { if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); aiV2Send(); } }); $('#aiSuggestions').querySelectorAll('[data-ai-prompt]').forEach(button => button.addEventListener('click', () => { $('#aiInput').value = button.dataset.aiPrompt; AppState.aiContextRequest = aiV2ContextRequest(button.dataset.aiAction || ''); $('#aiInput').focus(); })); aiV2UpdateProviderStatus(); aiV2UpdateContextSummary();
}

const AIAssistantWidget = Object.freeze({
  init: initAiAssistantV2,
  open: () => aiV2Open(true),
  close: () => aiV2Open(false),
  stop: aiV2Stop,
  reset: resetAiUserState,
  refreshContext: aiV2UpdateContextSummary,
});
if (typeof window !== 'undefined') window.AIAssistantWidget = AIAssistantWidget;
