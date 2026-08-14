const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

function loadClientSettings(initialLocal = {}, fetchImpl = null) {
  const values = new Map(); const localValues = new Map();
  Object.entries(initialLocal).forEach(([key, value]) => localValues.set(key, String(value)));
  const context = {
    URL,
    AppState: { authGeneration: 0, isAuthenticated: true, token: 'test-token' },
    APP_CONFIG: { ai: { providers: [{ id: 'yunzhiyuan', label: 'YUNZHIYUAN', baseUrl: 'https://api.yunzhiyuan.net', models: ['deepseek-v4-pro'] }] } },
    getApiUrl: value => value,
    fetch: fetchImpl || (() => { throw new Error('fetch not configured'); }),
    AbortController,
    TextDecoder,
    TextEncoder,
    setTimeout,
    clearTimeout,
    sessionStorage: { getItem: key => values.get(key) || null, setItem: (key, value) => values.set(key, String(value)), removeItem: key => values.delete(key) },
    localStorage: { getItem: key => localValues.get(key) || null, setItem: (key, value) => localValues.set(key, String(value)), removeItem: key => localValues.delete(key) },
  };
  context.__fields = {};
  context.$ = selector => context.__fields[selector];
  const secretSource = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'ai-secret-store.js'), 'utf8');
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'ai-assistant-v2.js'), 'utf8');
  context.EventBus = { emit() {}, on() {} };
  vm.runInNewContext(`${secretSource}\n${source}\nglobalThis.__test = { AISecretStore, aiV2GetApiKey, aiV2SetApiKey, aiV2ValidateBaseUrl, aiV2PersistProviderProfile, aiV2Profile, aiV2ReplyPlaceholder, aiV2ModelSupportsVision, aiV2HasVisibleResponse, aiV2CustomProviders, aiV2Stream, aiV2CurrentFormSettings, aiV2Settings };`, context);
  return { ...context.__test, setFields: fields => { context.__fields = fields; } };
}

test('AI provider settings reject persistent URL credentials and isolate session keys', () => {
  const client = loadClientSettings();
  assert.equal(client.aiV2ValidateBaseUrl('https://gateway.example.test/v1?token=secret'), '');
  assert.equal(client.aiV2ValidateBaseUrl('https://operator:secret@gateway.example.test/v1'), '');
  assert.equal(client.aiV2ValidateBaseUrl('https://gateway.example.test/v1'), 'https://gateway.example.test/v1');
  client.aiV2SetApiKey('provider-a', 'key-a');
  client.aiV2SetApiKey('provider-b', 'key-b');
  assert.equal(client.aiV2GetApiKey('provider-a'), 'key-a');
  assert.equal(client.aiV2GetApiKey('provider-b'), 'key-b');
});

test('AI secrets use provider-scoped session keys and clear on logout', () => {
  const client = loadClientSettings();
  client.AISecretStore.set('yunzhiyuan', 'key-a');
  client.AISecretStore.set('glm', 'key-b');
  assert.equal(client.aiV2GetApiKey('yunzhiyuan'), 'key-a');
  assert.equal(client.aiV2GetApiKey('glm'), 'key-b');
  assert.equal(client.aiV2GetApiKey('kimi'), '');
  client.AISecretStore.clear();
  assert.equal(client.AISecretStore.has('yunzhiyuan'), false);
  assert.equal(client.AISecretStore.has('glm'), false);
});

test('provider test and chat settings resolve the same current provider secret', () => {
  const client = loadClientSettings();
  client.setFields({
    '#settingAiProvider': { value: 'yunzhiyuan' },
    '#settingAiBaseUrl': { value: 'https://api.yunzhiyuan.net' },
    '#settingAiModel': { value: 'deepseek-v4-pro' },
    '#settingAiReasoning': { checked: false },
  });
  client.AISecretStore.set('yunzhiyuan', 'session-key');
  const providerTest = client.aiV2CurrentFormSettings();
  const chat = client.aiV2Settings();
  assert.equal(providerTest.apiKey, 'session-key');
  assert.equal(chat.apiKey, providerTest.apiKey);
});

test('AI provider profiles retain the selected built-in model independently', () => {
  const client = loadClientSettings();
  client.aiV2PersistProviderProfile({ provider: 'deepseek', baseUrl: 'https://api.deepseek.com', model: 'deepseek-v4-flash', reasoning: false });
  client.aiV2PersistProviderProfile({ provider: 'glm', baseUrl: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-5', reasoning: true });
  assert.equal(JSON.stringify(client.aiV2Profile({ id: 'deepseek' })), JSON.stringify({ baseUrl: 'https://api.deepseek.com', model: 'deepseek-v4-flash', reasoning: false }));
  assert.equal(JSON.stringify(client.aiV2Profile({ id: 'glm' })), JSON.stringify({ baseUrl: 'https://open.bigmodel.cn/api/paas/v4', model: 'glm-5', reasoning: true }));
});

test('AI stream status stops showing connection text after the first connection', () => {
  const client = loadClientSettings();
  assert.equal(client.aiV2ReplyPlaceholder({ streaming: true, phase: 'connecting' }), '正在建立首次模型连接…');
  assert.equal(client.aiV2ReplyPlaceholder({ streaming: true, phase: 'streaming' }), '正在生成回复…');
  assert.equal(client.aiV2ReplyPlaceholder({ streaming: true, phase: 'thinking' }), '正在分析问题…');
});

test('AI upstream readiness requires visible model content', () => {
  const client = loadClientSettings();
  assert.equal(client.aiV2HasVisibleResponse('   '), false);
  assert.equal(client.aiV2HasVisibleResponse('OK'), true);
});

test('AI stream marks the upstream ready only after visible content arrives', async () => {
  const chunks = [new TextEncoder().encode('data: {"choices":[{"delta":{"content":"OK"}}]}\n\n')];
  const client = loadClientSettings({}, async () => ({ status: 200, ok: true, body: { getReader: () => ({ read: async () => chunks.length ? { value: chunks.shift(), done: false } : { value: undefined, done: true } }) } }));
  let connected = 0; let received = '';
  await client.aiV2Stream({}, value => { received += value; }, () => {}, () => { connected += 1; });
  assert.equal(received, 'OK');
  assert.equal(connected, 1);

  const emptyClient = loadClientSettings({}, async () => ({ status: 200, ok: true, body: { getReader: () => ({ read: async () => ({ value: undefined, done: true }) }) } }));
  let emptyConnected = 0;
  await emptyClient.aiV2Stream({}, () => {}, () => {}, () => { emptyConnected += 1; });
  assert.equal(emptyConnected, 0);
});

test('AI vision capability is resolved by model before provider default', () => {
  const client = loadClientSettings();
  const provider = { id: 'deepseek', vision: false, visionModels: ['deepseek-v4-pro'] };
  assert.equal(client.aiV2ModelSupportsVision(provider, 'deepseek-v4-pro'), true);
  assert.equal(client.aiV2ModelSupportsVision(provider, 'deepseek-v4-flash'), false);
  assert.equal(client.aiV2ModelSupportsVision({ vision: true }, 'other-model'), true);
});

test('custom AI providers keep vision capability per model', () => {
  const client = loadClientSettings({ panel_ai_custom_providers: JSON.stringify([{ id: 'custom-a', label: 'Gateway', baseUrl: 'https://gateway.example.test/v1', models: ['text', 'vision'], visionModels: ['vision'] }]) });
  const provider = client.aiV2CustomProviders()[0];
  assert.equal(client.aiV2ModelSupportsVision(provider, 'text'), false);
  assert.equal(client.aiV2ModelSupportsVision(provider, 'vision'), true);
});

test('legacy custom providers keep their existing vision capability', () => {
  const client = loadClientSettings({ panel_ai_custom_providers: JSON.stringify([{ id: 'legacy', label: 'Legacy', baseUrl: 'https://legacy.example.test/v1', models: ['legacy-vision'], vision: true }]) });
  const provider = client.aiV2CustomProviders()[0];
  assert.equal(client.aiV2ModelSupportsVision(provider, 'legacy-vision'), true);
});
