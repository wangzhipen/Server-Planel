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
  vm.runInNewContext(`${source}\nglobalThis.__test = { aiV2GetApiKey, aiV2SetApiKey, aiV2ValidateBaseUrl, aiV2PersistProviderProfile, aiV2Profile };`, context);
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
