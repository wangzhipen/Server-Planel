const test = require('node:test');
const assert = require('node:assert/strict');

const { normalizeHost, upsertHost, removeHost, sortHosts, findEditableHost } = require('../../js/host-model');

test('saved hosts keep a safe custom name and normalized SSH fields', () => {
  const host = normalizeHost({ host: ' 192.168.1.10 ', port: '2200', username: ' root ', password: 'secret', name: ' 生产 Web 01 ' });
  assert.deepEqual(host, {
    id: host.id,
    name: '生产 Web 01',
    host: '192.168.1.10',
    port: 2200,
    desktopPort: 3389,
    username: 'root',
    platform: 'linux',
    environment: 'physical',
    monitorBackend: 'auto',
    connectionMode: 'direct',
    password: 'secret',
  });
  const windows = normalizeHost({ host: 'win.example', username: 'Administrator', password: 'secret', platform: 'windows', desktopPort: 3390 });
  assert.equal(windows.platform, 'windows');
  assert.equal(windows.desktopPort, 3390);
  assert.throws(() => normalizeHost({ host: 'host; reboot', username: 'root' }), /主机地址/);
  assert.throws(() => normalizeHost({ host: 'server.local', username: 'root', name: '<script>' }), /主机名/);
  const vmware = normalizeHost({ host: 'vm01.example', username: 'root', password: 'secret', environment: 'vmware', monitorBackend: 'prometheus' });
  assert.equal(vmware.environment, 'vmware');
  assert.equal(vmware.monitorBackend, 'prometheus');
});

test('saved host list updates by id, sorts recent connections, and removes by id', () => {
  const first = normalizeHost({ id: 'a', host: 'a.example', username: 'root', name: 'A', lastConnectedAt: '2026-08-09T00:00:00.000Z' });
  const second = normalizeHost({ id: 'b', host: 'b.example', username: 'root', name: 'B', lastConnectedAt: '2026-08-10T00:00:00.000Z' });
  const updated = upsertHost([first], { ...second, id: 'a' });
  assert.equal(updated.length, 1);
  assert.equal(updated[0].name, 'B');
  assert.deepEqual(sortHosts([first, second]).map(item => item.id), ['b', 'a']);
  assert.deepEqual(removeHost(updated, 'a'), []);
});

test('switching Agent and Direct modes never reuses a Host from the other connection mode', () => {
  const agent = normalizeHost({ id: 'agent-1', host: '192.168.64.125', connectionMode: 'agent', name: 'VM Agent' });
  const direct = normalizeHost({ id: 'direct-1', host: '192.168.64.125', connectionMode: 'direct', username: 'root', name: 'VM SSH' });
  assert.equal(findEditableHost([agent, direct], 'agent-1', { host: '192.168.64.125', connectionMode: 'direct', username: 'root', port: 22 }).id, 'direct-1');
  assert.equal(findEditableHost([agent], 'agent-1', { host: '192.168.64.125', connectionMode: 'direct', username: 'root', port: 22 }), null);
  assert.equal(findEditableHost([agent], '', { host: '192.168.64.125', connectionMode: 'agent' }).id, 'agent-1');
});
