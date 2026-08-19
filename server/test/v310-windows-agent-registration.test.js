'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { _test } = require('../routes/assets');

test('Windows Agent registration emits PowerShell installer command', () => {
  const result = _test.presentRegistration({ agentId: 'agent-1', registrationToken: 'one-time-token', registrationExpiresAt: Date.now() + 60000 }, 'host-1', 'http://panel.example.test', 'windows');
  assert.match(result.installCommand, /install\.ps1/);
  assert.match(result.installCommand, /ExecutionPolicy Bypass/);
  assert.match(result.installCommand, /one-time-token/);
  assert.doesNotMatch(result.installCommand, /install\.sh/);
  assert.doesNotMatch(result.installCommand, /TLS|certificate|https:/i);
});
