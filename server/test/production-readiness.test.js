'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { evaluateProductionReadiness, assertProductionConfiguration } = require('../production-readiness');

const secureEnvironment = {
  NODE_ENV: 'production',
  PANEL_JWT_SECRET: 'a'.repeat(48),
  PANEL_CREDENTIAL_ENCRYPTION_KEY: Buffer.alloc(32, 2).toString('base64'),
  PANEL_AUTH_USER: 'admin',
  PANEL_AUTH_PASSWORD: 'a-strong-password',
  PANEL_AUTH_FILE: '/etc/server-panel/auth.json',
  REQUIRE_SSH_HOST_KEY: 'true',
  SSH_HOST_KEY_FINGERPRINTS: 'server.example.com:22=SHA256:trusted',
  PANEL_UPLOAD_DIR: '/var/lib/server-panel/uploads',
  PANEL_LOG_DIR: '/var/log/server-panel',
  REMOTE_DESKTOP_ENABLED: 'true',
  REMOTE_DESKTOP_URL: 'https://guacamole.example.com/guacamole',
  GUACAMOLE_JSON_SECRET: '00112233445566778899aabbccddeeff',
  PROMETHEUS_URL: 'https://prometheus.example.com',
  PANEL_HTTP_BOUNDARY_CONFIRMED: 'true',
};

test('production readiness reports safe deploy checks without returning secrets', () => {
  const result = evaluateProductionReadiness({ env: secureEnvironment, storageWritable: true });
  assert.equal(result.status, 'ready');
  assert.equal(result.blockers, 0);
  assert.equal(result.credentialStorage, 'ready');
  assert.equal(result.checks.every(item => ['pass', 'warning', 'fail'].includes(item.status)), true);
  assert.equal(JSON.stringify(result).includes(secureEnvironment.PANEL_JWT_SECRET), false);
  assert.equal(JSON.stringify(result).includes(secureEnvironment.PANEL_AUTH_PASSWORD), false);
});

test('credential storage readiness rejects missing and malformed keys without exposing the key', () => {
  const missing = evaluateProductionReadiness({ env: { ...secureEnvironment, PANEL_CREDENTIAL_ENCRYPTION_KEY: '' }, storageWritable: true });
  const invalid = evaluateProductionReadiness({ env: { ...secureEnvironment, PANEL_CREDENTIAL_ENCRYPTION_KEY: Buffer.alloc(16).toString('base64') }, storageWritable: true });
  assert.equal(missing.credentialStorage, 'unavailable');
  assert.equal(invalid.credentialStorage, 'unavailable');
  assert.equal(missing.checks.find(item => item.id === 'credential-storage').status, 'fail');
  assert.ok(missing.blockers >= 1);
  assert.doesNotThrow(() => assertProductionConfiguration(missing));
  assert.equal(JSON.stringify(invalid).includes(Buffer.alloc(16).toString('base64')), false);
});

test('strict production configuration rejects weak transport and host verification', () => {
  const env = { ...secureEnvironment, PANEL_JWT_SECRET: 'short', REQUIRE_SSH_HOST_KEY: 'false', SSH_HOST_KEY_FINGERPRINTS: '' };
  const result = evaluateProductionReadiness({ env, storageWritable: true });
  assert.equal(result.status, 'blocked');
  assert.ok(result.blockers >= 2);
  assert.throws(() => assertProductionConfiguration(result), /生产配置未通过/);
});

test('HTTP-only transport does not require certificate settings', () => {
  const env = { ...secureEnvironment, TLS_KEY_PATH: '', TLS_CERT_PATH: '', REQUIRE_TLS: 'true' };
  const result = evaluateProductionReadiness({ env, storageWritable: true });
  assert.equal(result.checks.find(item => item.id === 'transport').status, 'pass');
  assert.doesNotThrow(() => assertProductionConfiguration(result));
});

test('HTTP-only transport still requires an explicitly controlled network boundary', () => {
  const env = { ...secureEnvironment, PANEL_HTTP_BOUNDARY_CONFIRMED: 'false' };
  const result = evaluateProductionReadiness({ env, storageWritable: true });
  assert.equal(result.checks.find(item => item.id === 'transport').status, 'fail');
  assert.throws(() => assertProductionConfiguration(result), /HTTP\/WS/);
});
