'use strict';

/** Regression coverage for the authenticated Agent operations channel and UI entry point. */
const assert = require('node:assert/strict');
const fs = require('fs');
const net = require('net');
const path = require('path');
const test = require('node:test');
const { EventEmitter } = require('events');
const { createAgentChannelRegistry } = require('../services/agent-channel');
const { createAgentTcpRelay } = require('../services/agent-tcp-relay');
const { createAgentFileTransfer } = require('../services/agent-file-transfer');

test('Agent TCP relay opens only an allowlisted loopback target after a client connects', async () => {
  const channels = createAgentChannelRegistry();
  const ws = new EventEmitter(); ws.readyState = 1; ws.sent = []; ws.send = value => ws.sent.push(JSON.parse(value)); ws.close = () => {};
  channels.attach('agent-1', ws);
  const relay = createAgentTcpRelay({ channels, ttlMs: 5000 });
  const endpoint = await relay.open('agent-1', 3389);
  assert.equal(ws.sent.some(message => message.type === 'tcp.open'), false);
  const client = net.createConnection({ host: endpoint.host, port: endpoint.port });
  await new Promise((resolve, reject) => { client.once('connect', resolve); client.once('error', reject); });
  await new Promise((resolve, reject) => {
    const deadline = Date.now() + 1000;
    const check = () => {
      if (ws.sent.some(message => message.type === 'tcp.open')) return resolve();
      if (Date.now() >= deadline) return reject(new Error('tcp.open was not sent after client connection'));
      setTimeout(check, 1);
    };
    check();
  });
  assert.deepEqual(ws.sent.find(message => message.type === 'tcp.open'), { type: 'tcp.open', sessionId: endpoint.sessionId, port: 3389 });
  client.write('hello');
  await new Promise(resolve => setTimeout(resolve, 20));
  assert.equal(ws.sent.some(message => message.type === 'tcp.data' && Buffer.from(message.data, 'base64').toString() === 'hello'), true);
  relay.route('agent-1', { type: 'tcp.data', sessionId: endpoint.sessionId, data: Buffer.from('world').toString('base64') });
  const reply = await new Promise(resolve => client.once('data', chunk => resolve(chunk.toString())));
  assert.equal(reply, 'world');
  client.destroy(); endpoint.close();
  await assert.rejects(relay.open('agent-1', 8080), /不受支持/);
});

test('Agent relay closes every listener when its channel disconnects', async () => {
  const channels = createAgentChannelRegistry();
  const ws = new EventEmitter(); ws.readyState = 1; ws.send = () => {}; ws.close = () => {};
  channels.attach('agent-1', ws);
  const relay = createAgentTcpRelay({ channels, ttlMs: 5000 });
  const endpoint = await relay.open('agent-1', 3389);
  relay.detach('agent-1');
  await new Promise(resolve => setTimeout(resolve, 20));
  await assert.rejects(new Promise((resolve, reject) => {
    const client = net.createConnection({ host: endpoint.host, port: endpoint.port }, resolve);
    client.once('error', reject);
  }));
});

test('AI assistant launcher is circular, draggable, persisted, and viewport bounded', () => {
  const root = path.join(__dirname, '..', '..');
  const html = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
  const css = fs.readFileSync(path.join(root, 'css', 'styles.css'), 'utf8');
  const client = fs.readFileSync(path.join(root, 'js', 'ai-assistant-v2.js'), 'utf8');
  assert.match(html, /id="aiLauncher"[^>]*可拖动/);
  assert.match(css, /\.ai-launcher \{[^}]*width: 52px;[^}]*height: 52px;[^}]*border-radius: 50%/);
  assert.match(css, /touch-action: none/);
  assert.match(client, /pointerdown/); assert.match(client, /pointermove/); assert.match(client, /pointercancel/);
  assert.match(client, /Math\.hypot\(dx, dy\) < 6/);
  assert.match(client, /panel_ai_launcher_position/);
  assert.match(client, /window\.innerWidth - launcher\.offsetWidth/);
  assert.match(client, /orientationchange/);
  const design = fs.readFileSync(path.join(root, 'css', 'v3.css'), 'utf8');
  assert.match(design, /\.ai-assistant \{[\s\S]*?position: fixed;[\s\S]*?width: min\(420px,[\s\S]*?height: min\(620px,/);
  assert.match(design, /\.ai-assistant \.ai-composer-actions \{ display: grid; grid-template-columns: minmax\(0, 1fr\) auto auto auto; \}/);
  assert.match(design, /\.ai-launcher\.active \{ opacity: 0; pointer-events: none; \}/);
  assert.match(html, /css\/styles\.css\?v=__ASSET_VERSION__/);
  assert.match(html, /js\/ai-assistant-v2\.js\?v=__ASSET_VERSION__/);
  assert.match(client, /const AIAssistantWidget = Object\.freeze/);
  assert.doesNotMatch(client, /querySelector\('\.ai-action-icon'\)/);
  const assistantMarkup = html.slice(html.indexOf('id="aiLauncher"'), html.indexOf('<!-- ===== JS'));
  assert.doesNotMatch(assistantMarkup, /<\/span\s*\n/);
  assert.match(assistantMarkup, /id="aiLauncher"[\s\S]*?<\/button>\s*<aside class="ai-assistant"/);
  assert.match(assistantMarkup, /<aside class="ai-assistant"[\s\S]*?id="btnSendAi"[\s\S]*?<\/aside>/);
});

test('Agent file upload streams bounded chunks and waits for acknowledgements', async () => {
  const channels = createAgentChannelRegistry();
  const ws = new EventEmitter(); ws.readyState = 1; ws.close = () => {};
  channels.attach('agent-1', ws);
  const transfer = createAgentFileTransfer({ channels, timeoutMs: 1000, chunkSize: 32 });
  const sent = [];
  ws.send = raw => {
    const message = JSON.parse(raw); sent.push(message);
    queueMicrotask(() => {
      if (message.type === 'file.open') transfer.route('agent-1', { type: 'file.opened', transferId: message.transferId });
      if (message.type === 'file.data') transfer.route('agent-1', { type: 'file.ack', transferId: message.transferId, sequence: message.sequence });
      if (message.type === 'file.close') transfer.route('agent-1', { type: 'file.completed', transferId: message.transferId, path: `/var/tmp/${message.transferId}.js`, checksum: message.checksum });
    });
  };
  const result = await transfer.upload('agent-1', [{ path: __filename, originalname: '../agent test.js', size: fs.statSync(__filename).size }], '/var/tmp/panel');
  assert.equal(result.length, 1); assert.match(result[0].savedName, /agent_test\.js$/);
  const chunks = sent.filter(message => message.type === 'file.data');
  assert.ok(chunks.length > 1); assert.ok(chunks.every(message => Buffer.from(message.data, 'base64').length <= 32));
  assert.deepEqual(chunks.map(message => message.sequence), chunks.map((_message, index) => index));
  assert.equal(sent.some(message => message.directory === '/var/tmp/panel'), true);
  assert.match(sent.find(message => message.type === 'file.close').checksum, /^[a-f0-9]{64}$/);
  assert.equal(result[0].checksumAlgorithm, 'sha256');
  await assert.rejects(transfer.upload('agent-1', [{ path: __filename, originalname: 'x', size: 1 }], '/proc/panel'), /特殊目录/);
});

test('Agent upload client does not require a Direct SSH ticket', () => {
  const root = path.join(__dirname, '..', '..');
  const uploader = fs.readFileSync(path.join(root, 'js', 'uploader.js'), 'utf8');
  const runtime = fs.readFileSync(path.join(root, 'server', 'agent-runtime.py'), 'utf8');
  assert.match(uploader, /const agentMode = AppState\.sshConfig\?\.connectionMode === 'agent'/);
  assert.match(uploader, /if \(!agentMode && AppState\.activeHostId\)/);
  assert.match(uploader, /if \(AppState\.sshConfig\?\.connectionMode === 'agent'\) return Boolean/);
  assert.match(runtime, /kind == 'file\.open'/); assert.match(runtime, /kind == 'file\.data'/); assert.match(runtime, /kind == 'file\.close'/);
  assert.match(runtime, /os\.rename\(upload\['temporary'\], upload\['destination'\]\)/);
  assert.doesNotMatch(runtime, /os\.remove|os\.unlink/);
});

test('Agent operations channel rejects disabled and non-Agent Hosts', () => {
  const server = fs.readFileSync(path.join(__dirname, '..', 'server.js'), 'utf8');
  assert.match(server, /const host = await hostRepository\?\.get\(identity\.hostId\)/);
  assert.match(server, /!host\.enabled \|\| host\.connectionMode !== 'agent'/);
  assert.match(server, /AGENT_HOST_UNAVAILABLE/);
});

test('Agent runtime owns one metric heartbeat while the legacy timer stays disabled', () => {
  const runtime = fs.readFileSync(path.join(__dirname, '..', 'agent-runtime.py'), 'utf8');
  const installer = fs.readFileSync(path.join(__dirname, '..', 'agent-installer.js'), 'utf8');
  assert.match(runtime, /this is the single metric heartbeat/);
  assert.match(runtime, /def heartbeat_loop\(\)/);
  assert.match(installer, /disable --now server-panel-agent\.timer/);
  assert.match(installer, /PrivateTmp=false/);
  assert.match(installer, /systemctl enable server-panel-agent\.service\s+systemctl restart server-panel-agent\.service/);
});

test('Agent monitoring keeps a realtime view backed by the latest heartbeat sample', () => {
  const monitor = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'monitor.js'), 'utf8');
  assert.match(monitor, /currentHost\?\.connectionMode === 'agent'/);
  assert.match(monitor, /monitor\/current/);
  assert.match(monitor, /Agent 尚未上报监控样本/);
});

test('Agent installer emits current runtime metadata and closed shell cleanup', () => {
  const { buildAgentInstallScript } = require('../agent-installer');
  const { version } = require('../package.json');
  const script = buildAgentInstallScript();
  assert.equal(script.includes(`'version': '${version}'`), true);
  assert.match(script, /echo "Agent [^\n]+"/);
  const server = fs.readFileSync(path.join(__dirname, '..', 'server.js'), 'utf8');
  assert.match(server, /session\._cleanupTerminalSession\?\.\(`Agent Shell/);
});

test('Windows Hosts cannot be saved with the Linux-only Agent runtime', () => {
  const connection = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'connection.js'), 'utf8');
  const assets = fs.readFileSync(path.join(__dirname, '..', 'routes', 'assets.js'), 'utf8');
  assert.match(connection, /Agent runtime 仅支持 Linux/);
  assert.match(assets, /install\.ps1/);
});

test('Agent runtime download normalizes Windows line endings for Linux shebang execution', () => {
  const agentsRoute = fs.readFileSync(path.join(__dirname, '..', 'routes', 'agents.js'), 'utf8');
  assert.match(agentsRoute, /\.replace\(\/\\r\\n\/g, '\\n'\)/);
  const runtime = fs.readFileSync(path.join(__dirname, '..', 'agent-runtime.py'), 'utf8').replace(/\r\n/g, '\n');
  assert.equal(runtime.startsWith('#!/usr/bin/env python3\n'), true);
  assert.equal(runtime.includes('\r\n'), false);
});
