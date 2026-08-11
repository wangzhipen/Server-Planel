const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

function loadClientSettings() {
  const values = new Map(); const localValues = new Map();
  const context = {
    URL,
    sessionStorage: { getItem: key => values.get(key) || null, setItem: (key, value) => values.set(key, String(value)), removeItem: key => values.delete(key) },
    localStorage: { getItem: key => localValues.get(key) || null, setItem: (key, value) => localValues.set(key, String(value)), removeItem: key => localValues.delete(key) },
  };
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'ai-assistant-v2.js'), 'utf8');
  vm.runInNewContext(`${source}\nglobalThis.__test = { aiV2GetApiKey, aiV2SetApiKey, aiV2ValidateBaseUrl, aiV2PersistProviderProfile, aiV2Profile, aiV2ReplyPlaceholder, aiV2ModelSupportsVision };`, context);
  return context.__test;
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

test('AI vision capability is resolved by model before provider default', () => {
  const client = loadClientSettings();
  const provider = { id: 'deepseek', vision: false, visionModels: ['deepseek-v4-pro'] };
  assert.equal(client.aiV2ModelSupportsVision(provider, 'deepseek-v4-pro'), true);
  assert.equal(client.aiV2ModelSupportsVision(provider, 'deepseek-v4-flash'), false);
  assert.equal(client.aiV2ModelSupportsVision({ vision: true }, 'other-model'), true);
});
