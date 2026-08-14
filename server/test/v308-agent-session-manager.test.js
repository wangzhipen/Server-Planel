'use strict';

/** V3.0.8 Agent session authorization and cleanup contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const { createAgentSessionManager } = require('../services/agent-session-manager');
const { createAgentFileTransfer } = require('../services/agent-file-transfer');

test('Agent sessions bind agent, Host, user, and purpose', () => {
  const manager = createAgentSessionManager({ now: () => 10 });
  const session = manager.create({ sessionId: 's1', agentId: 'a1', hostId: 'h1', userId: 'u1', purpose: 'shell' });
  assert.equal(manager.assert({ sessionId: 's1', agentId: 'a1', hostId: 'h1', userId: 'u1', purpose: 'shell' }), session);
  for (const mismatch of [{ agentId: 'a2' }, { hostId: 'h2' }, { userId: 'u2' }, { purpose: 'upload' }]) {
    assert.throws(() => manager.assert({ sessionId: 's1', ...mismatch }), error => error.code === 'AGENT_SESSION_FORBIDDEN');
  }
});

test('Agent disconnect invalidates every owned session without touching other Agents', () => {
  const manager = createAgentSessionManager();
  manager.create({ sessionId: 'shell', agentId: 'a1', hostId: 'h1', userId: 'u1', purpose: 'shell' });
  manager.create({ sessionId: 'upload', agentId: 'a1', hostId: 'h1', userId: 'u1', purpose: 'upload' });
  manager.create({ sessionId: 'rdp', agentId: 'a2', hostId: 'h2', userId: 'u1', purpose: 'rdp' });
  assert.deepEqual(manager.detachAgent('a1').map(item => item.sessionId).sort(), ['shell', 'upload']);
  assert.equal(manager.get('shell'), null);
  assert.equal(manager.get('rdp').agentId, 'a2');
});

test('Agent file replies require the complete upload session binding', () => {
  const manager = createAgentSessionManager();
  const transfer = createAgentFileTransfer({ channels: { online: () => true, send: () => true }, sessions: manager });
  manager.create({ sessionId: 'transfer-1', agentId: 'a1', hostId: 'h1', userId: 'u1', purpose: 'upload' });
  assert.equal(transfer.route('a2', { type: 'file.ack', transferId: 'transfer-1' }), false);
  assert.equal(manager.get('transfer-1').hostId, 'h1');
});
