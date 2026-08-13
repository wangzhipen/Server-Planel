/** V1.1B audit sanitization and frontend network-state regressions. */
'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const fs = require('fs');
const path = require('path');
const { sanitizeForLog } = require('../middleware/logger');

test('audit sanitizer redacts nested secrets without throwing on circular values', () => {
  const input = { password: '123', privateKey: 'key', nested: { Authorization: 'Bearer token', apiKey: 'api-key' }, list: [{ connectionTicket: 'ticket' }], body: Buffer.from('content') };
  input.self = input;
  const safe = sanitizeForLog(input);
  assert.equal(safe.password, '[REDACTED]');
  assert.equal(safe.privateKey, '[REDACTED]');
  assert.equal(safe.nested.Authorization, '[REDACTED]');
  assert.equal(safe.nested.apiKey, '[REDACTED]');
  assert.equal(safe.list[0].connectionTicket, '[REDACTED]');
  assert.match(safe.body, /^\[Buffer:/);
  assert.equal(safe.self, '[CIRCULAR]');
});

test('network state model separates health, readiness and authentication', () => {
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'network.js'), 'utf8');
  for (const state of ['OFFLINE', 'BACKEND_ONLINE', 'BACKEND_NOT_READY', 'AUTHENTICATED', 'AUTH_EXPIRED']) assert.match(source, new RegExp(state));
  assert.match(source, /\/api\/health/);
  assert.match(source, /\/api\/ready/);
  assert.match(source, /\/api\/auth\/me/);
  assert.match(source, /const disablePanelActions = next === NetworkState\.OFFLINE \|\| next === NetworkState\.BACKEND_NOT_READY/);
  assert.match(source, /document\.body\.classList\.toggle\('is-offline', disablePanelActions\)/);
  assert.doesNotMatch(source, /document\.body\.classList\.toggle\('is-offline', !usable\)/);
});

test('upload module exposes a single state transition entry point', () => {
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'uploader.js'), 'utf8');
  assert.match(source, /const UploadState/);
  assert.match(source, /function setUploadState/);
  assert.match(source, /UploadState\.VALIDATING/);
  assert.match(source, /UploadState\.UPLOADING/);
});
