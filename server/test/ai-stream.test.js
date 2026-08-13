const test = require('node:test');
const assert = require('node:assert/strict');

const createAiStreamRouter = require('../routes/ai-stream');
const { createPinnedLookup, endpointCache, endpointsFor, extractProviderPart, prioritizeEndpoints, providerOptions, rememberEndpoint, shouldTryNextEndpoint, writeJsonAsStream } = createAiStreamRouter._test;

function responseCollector() {
  let output = '';
  return { write: value => { output += value; }, end: () => {}, get output() { return output; } };
}

test('AI endpoint candidates include /v1 for a provider root URL', () => {
  assert.deepEqual(endpointsFor('https://api.example.com'), ['https://api.example.com/v1/chat/completions', 'https://api.example.com/chat/completions']);
  assert.deepEqual(endpointsFor('https://api.example.com/v1'), ['https://api.example.com/v1/chat/completions']);
  assert.deepEqual(endpointsFor('https://api.yunzhiyuan.net'), ['https://api.yunzhiyuan.net/v1/chat/completions', 'https://api.yunzhiyuan.net/chat/completions']);
});

test('AI endpoints reject credentials, query strings, fragments and private addresses', () => {
  for (const baseUrl of [
    'https://operator:secret@gateway.example.test/v1',
    'https://gateway.example.test/v1?token=secret',
    'https://gateway.example.test/v1#fragment',
    'https://127.0.0.1/v1',
    'https://10.0.0.1/v1',
    'https://[::1]/v1',
  ]) assert.throws(() => endpointsFor(baseUrl));
});

test('AI verified lookup implements both single-address and all-address Node contracts', async () => {
  const lookup = createPinnedLookup([{ address: '104.21.77.43', family: 4 }, { address: '2606:4700:3030::6815:4d2b', family: 6 }]);
  const single = await new Promise((resolve, reject) => lookup('api.example.com', { family: 0 }, (error, address, family) => error ? reject(error) : resolve({ address, family })));
  const all = await new Promise((resolve, reject) => lookup('api.example.com', { all: true }, (error, addresses) => error ? reject(error) : resolve(addresses)));
  assert.deepEqual(single, { address: '104.21.77.43', family: 4 });
  assert.deepEqual(all, [{ address: '104.21.77.43', family: 4 }, { address: '2606:4700:3030::6815:4d2b', family: 6 }]);
});

test('AI endpoint cache reuses the previously successful compatible route', () => {
  const baseUrl = 'https://gateway.example.test'; const endpoints = endpointsFor(baseUrl);
  endpointCache.clear(); rememberEndpoint(baseUrl, endpoints[1]);
  assert.deepEqual(prioritizeEndpoints(baseUrl, endpoints), [endpoints[1], endpoints[0]]);
});

test('AI stream falls back when a provider root returns an HTML console at HTTP 200', () => {
  assert.equal(shouldTryNextEndpoint(200, 'text/html; charset=utf-8', 0, 2), true);
  assert.equal(shouldTryNextEndpoint(200, 'application/json', 0, 2), false);
  assert.equal(shouldTryNextEndpoint(200, 'text/html', 1, 2), false);
});

test('AI proxy disables hidden thinking for DeepSeek only when the user keeps it off', () => {
  assert.deepEqual(providerOptions('deepseek', false), { enable_thinking: false });
  assert.deepEqual(providerOptions('custom', false), {});
  assert.deepEqual(providerOptions('qwen', true), { enable_thinking: true });
});

test('AI stream compatibility extracts OpenAI delta, message and text content', () => {
  assert.deepEqual(extractProviderPart({ choices: [{ delta: { content: 'A', reasoning_content: 'r' } }] }), { content: 'A', reasoning: 'r' });
  assert.deepEqual(extractProviderPart({ choices: [{ message: { content: 'B' } }] }), { content: 'B', reasoning: '' });
  assert.deepEqual(extractProviderPart({ choices: [{ text: 'C' }] }), { content: 'C', reasoning: '' });
});

test('AI stream compatibility normalizes NDJSON responses', () => {
  const res = responseCollector();
  writeJsonAsStream('{"choices":[{"message":{"content":"hello"}}]}\n{"choices":[{"message":{"content":" world"}}]}', res);
  assert.match(res.output, /hello/);
  assert.match(res.output, /world/);
  assert.match(res.output, /data: \[DONE\]/);
});
