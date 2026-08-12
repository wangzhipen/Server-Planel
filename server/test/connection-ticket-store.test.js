'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { createConnectionTicketStore } = require('../connection-ticket-store');

function normalize(input) {
  if (!input.host || !input.username || (!input.password && !input.privateKey)) throw new Error('连接配置无效');
  return { host: input.host, port: Number(input.port || 22), username: input.username, password: input.password || '', privateKey: input.privateKey || '' };
}

test('RDP reachability tickets cannot authorize SSH or SFTP operations', () => {
  const store = createConnectionTicketStore(normalize);
  const ticket = store.issue({ username: 'admin' }, { host: 'win.example', username: 'Administrator', password: 'secret', platform: 'windows', desktopPort: 3390 }, 'rdp');
  assert.equal(store.get({ username: 'admin' }, ticket, { host: 'win.example', desktopPort: 3390 }, 'rdp').desktopPort, 3390);
  assert.throws(() => store.get({ username: 'admin' }, ticket, { host: 'win.example' }, 'ssh'), /尚未验证 SSH/);
});

test('SSH tickets remain bound to the tested user and target', () => {
  const store = createConnectionTicketStore(normalize);
  const ticket = store.issue({ username: 'admin' }, { host: 'linux.example', username: 'root', password: 'secret' }, 'ssh');
  assert.equal(store.get({ username: 'admin' }, ticket, { host: 'linux.example', username: 'root' }, 'ssh').host, 'linux.example');
  assert.throws(() => store.get({ username: 'other' }, ticket, {}, 'ssh'), /不属于当前用户/);
  assert.throws(() => store.get({ username: 'admin' }, ticket, { host: 'other.example' }, 'ssh'), /目标主机/);
});

test('connection tickets expose an expiry for safe client-side reuse', () => {
  const store = createConnectionTicketStore(normalize, { ttlMs: 60000 });
  const issued = store.issueWithMetadata({ username: 'admin' }, { host: 'linux.example', username: 'root', password: 'secret' }, 'ssh');
  assert.equal(typeof issued.ticket, 'string');
  assert.ok(issued.expiresAt > Date.now() + 50000);
  assert.equal(store.get({ username: 'admin' }, issued.ticket, { host: 'linux.example' }, 'ssh').host, 'linux.example');
});

test('connection tickets bind host purpose and one-time replay policy', () => {
  const store = createConnectionTicketStore(normalize);
  const issued = store.issueWithMetadata({ username: 'admin' }, { host: 'linux.example', username: 'root', password: 'secret' }, 'ssh', { hostId: 'host-1', purpose: 'upload', oneTime: true });
  assert.throws(() => store.get({ username: 'admin' }, issued.ticket, { hostId: 'host-2', purpose: 'upload' }, 'ssh'), /host binding/);
  assert.throws(() => store.get({ username: 'admin' }, issued.ticket, { hostId: 'host-1', purpose: 'monitor' }, 'ssh'), /purpose/);
  assert.equal(store.get({ username: 'admin' }, issued.ticket, { hostId: 'host-1', purpose: 'upload' }, 'ssh').hostId, 'host-1');
  assert.throws(() => store.get({ username: 'admin' }, issued.ticket, { hostId: 'host-1', purpose: 'upload' }, 'ssh'), /expired/);
});
