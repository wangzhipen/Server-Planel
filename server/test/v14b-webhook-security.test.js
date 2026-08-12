'use strict';

/** V1.4B webhook URL and signing security contract. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { normalizeWebhookUrl, sign } = require('../services/webhook-client');

test('webhook blocks unsafe schemes, localhost, metadata and private networks by default', () => {
  for (const value of ['http://example.test/hook', 'ftp://example.test/hook', 'file:///tmp/hook', 'https://127.0.0.1/hook', 'https://[::1]/hook', 'https://169.254.169.254/hook', 'https://10.0.0.1/hook', 'https://example.test/hook?token=secret']) assert.throws(() => normalizeWebhookUrl(value, {}));
  assert.equal(normalizeWebhookUrl('https://hooks.example.test/panel', {}).hostname, 'hooks.example.test');
  assert.equal(normalizeWebhookUrl('http://192.168.1.10/hook', { ALLOW_INSECURE_WEBHOOKS: 'true', ALLOW_PRIVATE_WEBHOOKS: 'true' }).protocol, 'http:');
});

test('webhook signature uses deterministic HMAC-SHA256 over raw JSON', () => {
  assert.equal(sign('{"event":"alert.firing"}', 'WebhookSecret-Test-123'), 'sha256=1aa69c482d5c62cc2726af395c62319ea0c36822e1b234f2ef1851e088dc0834');
});
