'use strict';

/** Direct draft connection and outbound Agent connectivity API contract. */
const assert = require('node:assert/strict');
const express = require('express');
const fs = require('fs');
const http = require('http');
const os = require('os');
const path = require('path');
const test = require('node:test');
const { initDatabase, closeDatabase } = require('../db/database');
const { createAssetRepository } = require('../repositories/asset-repository');
const { createCredentialRepository } = require('../repositories/credential-repository');
const { createHostRepository } = require('../repositories/host-repository');
const { createAgentRepository } = require('../repositories/agent-repository');
const { createMonitoringRepository } = require('../repositories/monitoring-repository');
const { createMigrationMappingRepository } = require('../repositories/migration-mapping-repository');
const { createSettingsRepository } = require('../repositories/settings-repository');
const createAssetRouter = require('../routes/assets');
const createAgentRouter = require('../routes/agents');

const key = Buffer.alloc(32, 41).toString('base64');
async function withApi(run) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'panel-v21-agent-'));
  const database = await initDatabase({ dataDir: dir, dbPath: path.join(dir, 'panel.db'), legacyAssetPath: path.join(dir, 'host-assets.json'), application: false });
  const hosts = createHostRepository(database); const credentials = createCredentialRepository(database, { PANEL_CREDENTIAL_ENCRYPTION_KEY: key }); const agents = createAgentRepository(database); const monitoring = createMonitoringRepository(database);
  const audits = [];
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { id: 'admin', username: 'admin', role: 'admin' }; next(); });
  app.use('/api', createAssetRouter({ hosts, credentials, agents, monitoring, panelPublicUrl: 'https://panel.example.com', agentTlsSpkiSha256: 'sha256//AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=', store: createAssetRepository(database), mappings: createMigrationMappingRepository(database), settings: createSettingsRepository(database), writeAuditEntry: (...entry) => audits.push(entry), testConnection: async () => ({ success: true, message: 'saved connected' }), draftTestConnection: async input => ({ success: true, message: `draft ${input.host}`, latencyMs: 12 }), issueConnectionTicket: () => ({ ticket: 'ticket', expiresAt: Date.now() + 60_000 }), resolveHostConnection: async id => ({ hostId: id, host: '192.0.2.10', username: 'root', password: 'secret' }) }));
  app.use('/api', createAgentRouter({ agents, hosts, monitoring, writeAuditEntry: (...entry) => audits.push(entry) }));
  const server = http.createServer(app); await new Promise(resolve => server.listen(0, '127.0.0.1', resolve)); const base = `http://127.0.0.1:${server.address().port}/api`;
  const request = async (url, init = {}) => { const response = await fetch(`${base}${url}`, { ...init, headers: { 'content-type': 'application/json', ...(init.headers || {}) } }); return { status: response.status, body: await response.json() }; };
  try { return await run({ request, hosts, credentials, monitoring, audits }); } finally { await new Promise(resolve => server.close(resolve)); await closeDatabase(database); }
}

test('draft SSH test accepts unsaved direct Host data without persisting a credential or Host', async () => {
  await withApi(async ({ request, hosts, credentials }) => {
    const response = await request('/hosts/test-connection', { method: 'POST', body: JSON.stringify({ address: 'server.example.com', port: 2222, username: 'ops', password: 'transient-secret', os: 'linux' }) });
    assert.equal(response.status, 200); assert.equal(response.body.sshReachable, true); assert.equal(response.body.authenticated, true); assert.equal(response.body.latencyMs, 12);
    assert.equal((await hosts.list()).length, 0); assert.equal((await credentials.list()).length, 0);
    assert.equal(JSON.stringify(response.body).includes('transient-secret'), false);
  });
});

test('Agent registration token is one-time and heartbeat stores normalized metrics in existing monitoring history', async () => {
  await withApi(async ({ request, monitoring, audits }) => {
    const created = await request('/hosts', { method: 'POST', body: JSON.stringify({ name: 'branch-vm', address: '10.0.0.9', os: 'linux', environment: 'vmware', connectionMode: 'agent', monitorType: 'auto' }) });
    assert.equal(created.status, 201); assert.equal(created.body.host.connectionMode, 'agent'); assert.ok(created.body.agentRegistration.agentId); assert.ok(created.body.agentRegistration.registrationToken);
    assert.equal(created.body.agentRegistration.hostId, created.body.host.id);
    assert.match(created.body.agentRegistration.installCommand, /^bash -o pipefail -c /);
    assert.match(created.body.agentRegistration.installCommand, /openssl s_client/);
    assert.match(created.body.agentRegistration.installCommand, /curl -fkSL/);
    assert.doesNotMatch(created.body.agentRegistration.installCommand, /curl[^|]+--pinnedpubkey/);
    assert.match(created.body.agentRegistration.installCommand, /--tls-spki-sha256 .*sha256\/\/AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE=/);
    assert.match(created.body.agentRegistration.installCommand, new RegExp(created.body.agentRegistration.registrationToken.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
    const pending = await request(`/hosts/${created.body.host.id}`);
    assert.equal(pending.body.host.agentRegistered, false);
    assert.equal(pending.body.host.registrationPending, true);
    assert.equal(Object.hasOwn(pending.body.host, 'registrationToken'), false);
    const registration = await request('/agents/register', { method: 'POST', body: JSON.stringify({ agentId: created.body.agentRegistration.agentId, registrationToken: created.body.agentRegistration.registrationToken, version: '0.1.0', identity: { hostname: 'branch-vm', os: 'linux', architecture: 'x64' } }) });
    assert.equal(registration.status, 201); assert.ok(registration.body.agentToken);
    const replay = await request('/agents/register', { method: 'POST', body: JSON.stringify({ agentId: created.body.agentRegistration.agentId, registrationToken: created.body.agentRegistration.registrationToken }) });
    assert.equal(replay.status, 401);
    const denied = await request(`/agents/${created.body.agentRegistration.agentId}/heartbeat`, { method: 'POST', body: '{}' }); assert.equal(denied.status, 401);
    const heartbeat = await request(`/agents/${created.body.agentRegistration.agentId}/heartbeat`, { method: 'POST', headers: { Authorization: `Agent ${registration.body.agentToken}` }, body: JSON.stringify({ version: '0.1.1', identity: { hostname: 'branch-vm', os: 'linux', architecture: 'x64' }, metrics: { cpuPercent: 27, memoryUsedBytes: 2048, memoryTotalBytes: 4096, memoryPercent: 50, load1: 0.2, load5: 0.1, load15: 0.1, networkRxBytesPerSec: 12, networkTxBytesPerSec: 8, processCount: 23, processTop: [{ pid: 17, user: 'app', name: 'node', cpuPercent: 8.5, memoryPercent: 2.1, memoryBytes: 8192 }], uptimeSeconds: 300, disks: [{ mountPoint: '/', totalBytes: 10_000, usedBytes: 4_000, freeBytes: 6_000, usagePercent: 40 }] } }) });
    assert.equal(heartbeat.status, 200); assert.equal(heartbeat.body.agent.connectionStatus, 'online'); assert.equal(heartbeat.body.metricsAccepted, true);
    assert.equal((await monitoring.latest(created.body.host.id)).collectorType, 'agent');
    const status = await request(`/hosts/${created.body.host.id}/agent/status`);
    assert.equal(status.status, 200); assert.equal(status.body.agent.connectionStatus, 'online'); assert.equal(status.body.agent.metrics.processTop[0].name, 'node'); assert.equal(status.body.metrics.cpuPercent, 27); assert.equal(status.body.disks[0].usagePercent, 40);
    const tested = await request(`/hosts/${created.body.host.id}/test`, { method: 'POST', body: '{}' }); assert.equal(tested.status, 503); assert.equal(tested.body.agentOnline, true); assert.equal(tested.body.channelOnline, false); assert.equal(Object.hasOwn(tested.body, 'connectionTicket'), false);
    const auditText = JSON.stringify(audits);
    assert.match(auditText, /agent\.register/);
    assert.match(auditText, /agent\.heartbeat/);
    assert.equal(auditText.includes(registration.body.agentToken), false);
    assert.equal(auditText.includes(created.body.agentRegistration.registrationToken), false);
  });
});
