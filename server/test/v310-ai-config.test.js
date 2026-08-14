'use strict';

/** V3.1 AI configuration persistence boundary. */
const assert = require('node:assert/strict');
const test = require('node:test');
const express = require('express');
const http = require('node:http');
const createRouter = require('../routes/ai-providers');
const { createAIProviderRegistry } = require('../services/ai-provider-registry');

function request(app, method, path, body) {
  return new Promise((resolve, reject) => {
    const server = app.listen(0, () => {
      const port = server.address().port; const payload = body ? JSON.stringify(body) : '';
      const req = http.request({ port, method, path, headers: { 'Content-Type': 'application/json', 'Content-Length': Buffer.byteLength(payload) } }, response => { let raw = ''; response.on('data', chunk => { raw += chunk; }); response.on('end', () => { server.close(); resolve({ status: response.statusCode, body: JSON.parse(raw) }); }); });
      req.on('error', error => { server.close(); reject(error); }); if (payload) req.write(payload); req.end();
    });
  });
}

test('AI config persists safe provider metadata and never stores an API key', async () => {
  let row = null;
  const settings = { get: async () => row, set: async (_key, value) => { row = { key: 'ai.config', value }; return row; } };
  const store = { transaction: async work => work({}) };
  const app = express(); app.use(express.json()); app.use(createRouter({ registry: createAIProviderRegistry({ resolveLookup: async () => ({}) }), settings, store }));
  const saved = await request(app, 'PUT', '/ai/config', { providerId: 'yunzhiyuan', providerName: 'YunZhiYuan', baseUrl: 'https://api.example.com/v1', model: 'deepseek-v4-pro', vision: true, apiKey: 'do-not-store' });
  assert.equal(saved.status, 200);
  assert.equal(saved.body.config.model, 'deepseek-v4-pro');
  assert.equal(row.value.includes('do-not-store'), false);
  const loaded = await request(app, 'GET', '/ai/config');
  assert.deepEqual(loaded.body.config, saved.body.config);
});
