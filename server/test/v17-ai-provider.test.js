const test = require('node:test');
const assert = require('node:assert/strict');
const { createAIProviderRegistry, normalizeProfile, providerEndpoints } = require('../services/ai-provider-registry');
test('provider profiles reject private endpoints and retain capability metadata', () => {
  assert.throws(() => normalizeProfile({ baseUrl: 'https://127.0.0.1/v1', model: 'm' }), /private|loopback/);
  const profile = normalizeProfile({ type: 'custom', baseUrl: 'https://gateway.example.com/v1', model: 'vision-model', vision: true });
  assert.equal(profile.capabilities.vision, true); assert.equal(profile.baseUrl, 'https://gateway.example.com/v1');
});

test('OpenAI-compatible provider root prefers the standard v1 chat endpoint', () => {
  const profile = normalizeProfile({ type: 'custom', baseUrl: 'https://api.yunzhiyuan.net', model: 'deepseek-v3' });
  assert.deepEqual(providerEndpoints(profile), [
    'https://api.yunzhiyuan.net/v1/chat/completions',
    'https://api.yunzhiyuan.net/chat/completions',
  ]);
});

test('provider test reuses verified DNS lookup and returns the successful upstream status', async () => {
  const calls = [];
  const registry = createAIProviderRegistry({
    resolveLookup: async baseUrl => { assert.equal(baseUrl, 'https://api.yunzhiyuan.net'); return 'verified-lookup'; },
    request: async (_profile, _apiKey, endpoint, lookup) => {
      calls.push({ endpoint, lookup });
      return { reachable: true, modelUsable: true, latencyMs: 8, httpStatus: 200, providerResponse: 'OK' };
    },
  });
  const result = await registry.testConnection({ baseUrl: 'https://api.yunzhiyuan.net', model: 'deepseek-v3', apiKey: 'secret-for-test' });
  assert.equal(result.httpStatus, 200);
  assert.deepEqual(calls, [{ endpoint: 'https://api.yunzhiyuan.net/v1/chat/completions', lookup: 'verified-lookup' }]);
});
