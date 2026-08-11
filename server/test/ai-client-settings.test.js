const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

function loadClientSettings() {
  const values = new Map();
  const context = {
    URL,
    sessionStorage: { getItem: key => values.get(key) || null, setItem: (key, value) => values.set(key, String(value)), removeItem: key => values.delete(key) },
  };
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'ai-assistant-v2.js'), 'utf8');
  vm.runInNewContext(`${source}\nglobalThis.__test = { aiV2GetApiKey, aiV2SetApiKey, aiV2ValidateBaseUrl };`, context);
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
