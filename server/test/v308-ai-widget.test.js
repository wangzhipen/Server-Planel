'use strict';

/** V3.0.8 AI widget structure, lifecycle, and Host authorization contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const express = require('express');
const http = require('node:http');
const createAiStreamRouter = require('../routes/ai-stream');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

test('AI widget uses one idempotent component entry and the system icon contract', () => {
  const source = read('js/ai-assistant-v2.js'); const modules = read('js/core/panel-modules.js'); const html = read('index.html'); const css = read('css/v3.css');
  for (const id of ['aiLauncher', 'aiAssistant', 'aiMessages', 'aiInput', 'btnSendAi']) assert.match(html, new RegExp(`id="${id}"`));
  assert.match(source, /if \(aiWidgetInitialized\) return/);
  assert.match(source, /const AIAssistantWidget = Object\.freeze/);
  assert.match(source, /icon\.dataset\.uiIcon = busy \? 'stop' : 'bolt'/);
  assert.doesNotMatch(source, /\.ai-action-icon/);
  assert.match(modules, /root\.AIAssistantWidget\?\.open/);
  assert.match(css, /\.ai-assistant \{[\s\S]*?position: fixed/);
  assert.match(source, /const AI_ASSISTANT_POSITION_KEY = 'panel_ai_assistant_position'/);
  assert.match(source, /function aiV2BindAssistantDrag\(\)/);
  assert.match(source, /aiV2BindLauncherDrag\(\); aiV2BindAssistantDrag\(\)/);
  assert.match(source, /\.ai-workbench-header/);
  assert.match(html, /class="ai-workbench-header"[^>]*data-ai-drag-handle="true"/);
  assert.match(css, /--ai-assistant-radius: 20px;/);
  assert.match(css, /\.ai-assistant \{[\s\S]*?border-radius: var\(--ai-assistant-radius\);/);
  assert.match(css, /\.ai-assistant \.ai-workbench-header \{ cursor: move;[\s\S]*?touch-action: none; \}/);
  assert.match(css, /\.ai-assistant\.dragging \{[^}]*animation: none;/);
  assert.match(source, /lostpointercapture/);
});

test('AI chat rejects a nested unauthorized Host before contacting a Provider', async () => {
  let checked = '';
  const handler = createAiStreamRouter({ getHostAccessResolver: () => ({ assertAccess: async (_user, hostId) => { checked = hostId; throw Object.assign(new Error('当前账号无权访问该服务器'), { code: 'HOST_ACCESS_DENIED', status: 403 }); } }) });
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { id: 'member-1', username: 'member', role: 'member' }; next(); }); app.post('/api/ai/chat', handler);
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const response = await fetch(`http://127.0.0.1:${server.address().port}/api/ai/chat`, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify({ stream: true, apiKey: 'sk-test-value', baseUrl: 'https://example.com', model: 'test-model', messages: [{ role: 'user', content: 'status' }], contextRequest: { hostId: 'host-a' } }) });
    const body = await response.json(); assert.equal(response.status, 403); assert.equal(body.code, 'HOST_ACCESS_DENIED'); assert.equal(checked, 'host-a');
  } finally { await new Promise(resolve => server.close(resolve)); }
});

test('Provider test and chat share the same OpenAI-compatible endpoint builder', () => {
  const registry = read('server/services/ai-provider-registry.js');
  assert.match(registry, /const \{ endpointsFor, verifiedLookup \} = createAiStreamRouter\._test/);
  assert.match(registry, /function providerEndpoints\(profile\) \{ return endpointsFor\(profile\.baseUrl\); \}/);
});
