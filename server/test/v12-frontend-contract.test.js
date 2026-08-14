'use strict';

/** V1.2 browser protocol regression checks for server-managed credentials. */
const fs = require('fs');
const path = require('path');
const test = require('node:test');
const assert = require('node:assert/strict');

const root = path.join(__dirname, '..', '..');
const read = name => fs.readFileSync(path.join(root, 'js', name), 'utf8');

test('normal Host consumers send host identity and tickets without credential fields', () => {
  const terminal = read('terminal.js');
  const monitor = read('monitor.js');
  const uploader = read('uploader.js');
  const software = read('software.js');
  const hosts = read('hosts.js');

  assert.match(terminal, /JSON\.stringify\(\{ type: 'init', hostId: session\.cfg\.hostId, connectionTicket: session\.cfg\.connectionTicket \}\)/);
  assert.match(terminal, /if \(session\.cfg\.hostId\) \{[\s\S]*session\.cfg\.connectionMode !== 'agent'[\s\S]*HostStore\.issueTicket\(session\.cfg\.hostId, 'terminal'\)[\s\S]*\} else if \(!isConnectionTicketFresh\(\)\)/);
  assert.match(monitor, /http\.post\('\/api\/server-stats', \{ hostId, connectionTicket \}\)/);
  assert.match(uploader, /setRequestHeader\('X-Host-Id', cfg\.hostId \|\| AppState\.activeHostId\)/);
  assert.match(uploader, /setRequestHeader\('X-Connection-Ticket', AppState\.connectionTicket\)/);
  assert.match(software, /http\.post\('\/api\/software\/tasks', \{ hostId: payload\.hostId, operation: payload\.operation, software: payload\.softwareId/);
  assert.match(hosts, /const connectionTicket = cfg\.connectionMode === 'agent' \? '' : await HostStore\.issueTicket\(id, 'remote-desktop'\)/);
  assert.match(hosts, /http\.post\('\/api\/remote-desktop\/launch', \{ connectionTicket, hostId:/);
  assert.doesNotMatch(monitor, /http\.post\('\/api\/server-stats',[\s\S]{0,160}(password|privateKey)/);
  assert.doesNotMatch(software, /http\.post\('\/api\/software\/tasks',[\s\S]{0,320}(password|privateKey|connectionTicket)/);
  assert.doesNotMatch(hosts, /http\.post\('\/api\/remote-desktop\/launch',[\s\S]{0,220}(password|privateKey)/);
});

test('draft connection testing avoids requiring a Host ID while saved Host flows remain canonical', () => {
  const connection = read('connection.js');
  const software = read('software.js');
  const hosts = read('hosts.js');
  assert.match(connection, /HostStore\.save\(/);
  assert.match(connection, /\/api\/hosts\/test-connection/);
  assert.match(connection, /const data = existing[\s\S]*\/api\/hosts\/\$\{encodeURIComponent\(existing\.id\)\}\/test/);
  assert.doesNotMatch(connection, /http\.post\('\/api\/test-connection', cfg\)/);
  assert.match(hosts, /\/api\/hosts\/\$\{encodeURIComponent\(cfg\.hostId \|\| id\)\}\/test/);
  for (const route of ['compatibility', 'preflight']) assert.match(software, new RegExp(`/api/software/${route}`));
  assert.match(software, /hostId: AppState\.activeHostId/);
  assert.match(software, /'X-Connection-Ticket': connectionTicket/);
  assert.match(hosts, /http\.post\('\/api\/test-connections', \{ hostIds:/);
});

test('Host configuration exposes direct and Agent connectivity modes', () => {
  const connection = read('connection.js');
  const hosts = read('hosts.js');
  const html = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
  assert.match(connection, /data-connection-mode/);
  assert.match(connection, /connectionMode === 'agent'/);
  assert.match(hosts, /agentRegistration/);
  assert.match(html, /data-connection-mode="direct"/);
  assert.match(html, /data-connection-mode="agent"/);
  assert.match(html, /agentConnectionInfo/);
});

test('Agent monitoring uses persisted samples and the Agent process snapshot API', () => {
  const monitor = read('monitor.js');
  assert.match(monitor, /connectionMode === 'agent'/);
  assert.match(monitor, /loadMonitorHistory\(\)/);
  assert.match(monitor, /monitor\/processes\?sort=cpu&limit=10/);
  assert.match(monitor, /Agent 尚未上报进程快照/);
});

test('Agent Host saves use the server-issued Host ID even without an SSH credential', () => {
  const hosts = read('hosts.js');
  assert.match(hosts, /createdHostId = result\.host\?\.id/);
  assert.match(hosts, /item\.id === createdHostId/);
});

test('application state keeps the selected Host connectivity mode explicit', () => {
  const state = read('state.js');
  assert.match(state, /connectionMode: 'direct'/);
});

test('host management exposes guarded deletion through the shared modal component', () => {
  const hosts = read('hosts.js');
  assert.match(hosts, /data-host-delete=/);
  assert.match(hosts, /showModal\(\{ title: '删除主机',[\s\S]*type: 'danger'/);
  assert.match(hosts, /同步删除该主机的监控历史、磁盘样本和监控事件/);
  assert.match(hosts, /await HostStore\.remove\(id\)/);
});

test('legacy browser Host migration preserves the original localStorage source', () => {
  const hosts = read('hosts.js');
  assert.doesNotMatch(hosts, /localStorage\.removeItem\(HOSTS_STORAGE_KEY\)/);
  assert.match(hosts, /localStorage\.setItem\(scopedKey, JSON\.stringify\(legacy\)\)/);
});
