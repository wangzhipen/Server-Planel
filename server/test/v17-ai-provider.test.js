const test = require('node:test');
const assert = require('node:assert/strict');
const { normalizeProfile } = require('../services/ai-provider-registry');
test('provider profiles reject private endpoints and retain capability metadata', () => {
  assert.throws(() => normalizeProfile({ baseUrl: 'https://127.0.0.1/v1', model: 'm' }), /private|loopback/);
  const profile = normalizeProfile({ type: 'custom', baseUrl: 'https://gateway.example.com/v1', model: 'vision-model', vision: true });
  assert.equal(profile.capabilities.vision, true); assert.equal(profile.baseUrl, 'https://gateway.example.com/v1');
});
