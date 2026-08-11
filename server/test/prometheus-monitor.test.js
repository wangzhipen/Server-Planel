const test = require('node:test');
const assert = require('node:assert/strict');
const { readPrometheusConfig, collectPrometheusStats } = require('../prometheus-monitor');

test('Prometheus production config requires HTTPS unless internal HTTP is explicit', () => {
  assert.throws(() => readPrometheusConfig({ PROMETHEUS_URL: 'http://metrics.example' }), /HTTPS/);
  assert.equal(readPrometheusConfig({ PROMETHEUS_URL: 'http://127.0.0.1:9090' }).enabled, true);
  assert.equal(readPrometheusConfig({ PROMETHEUS_URL: 'http://metrics.internal', PROMETHEUS_ALLOW_INSECURE_HTTP: 'true' }).enabled, true);
});

test('Prometheus samples map into the existing monitor card contract', async () => {
  const values = [12.3, 64.2, 512 * 1024 * 1024, 1024 * 1024 * 1024, 41, 3600, .5, .4, .3, 2048, 1024];
  let index = 0;
  const stats = await collectPrometheusStats('server.example', { enabled: true, url: 'https://metrics.example', exporterPort: 9100 }, async (_config, expression) => {
    assert.match(expression, /instance="server\.example:9100"/);
    return values[index++];
  });
  assert.equal(stats.backend, 'prometheus');
  assert.equal(stats.cpuPercent, '12.3');
  assert.equal(stats.memoryPercent, '64.2');
  assert.equal(stats.processes, '-');
  assert.equal(stats.networkRxRate, 2048);
  assert.equal(stats.networkTxRate, 1024);
});

test('windows_exporter samples use the Windows metric contract and default port', async () => {
  const values = [18, 55, 3 * 1024 * 1024 * 1024, 8 * 1024 * 1024 * 1024, 33, 7200, 144, 4096, 2048];
  let index = 0;
  const stats = await collectPrometheusStats('win.example', { enabled: true, url: 'https://metrics.example', exporterPort: 9100, windowsExporterPort: 9182 }, async (_config, expression) => {
    assert.match(expression, /instance="win\.example:9182"/);
    return values[index++];
  }, 'windows');
  assert.equal(stats.backend, 'prometheus-windows');
  assert.equal(stats.processes, '144');
  assert.equal(stats.networkRxRate, 4096);
  assert.equal(stats.load1, null);
});
