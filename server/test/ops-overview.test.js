/** Operations overview regression tests. */
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

function loadOpsOverview() {
  const context = {
    AppState: { connected: true, sshConfig: {} },
    formatNetworkRate: value => `${Number(value).toFixed(1)} B/s`,
    formatTime: value => value,
    escapeHtml: value => String(value),
    $: () => null,
    EventBus: { on() {} },
  };
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'ops-overview.js'), 'utf8');
  vm.runInNewContext(`${source}\nglobalThis.__test = { opsNetworkText, opsRiskLevel, opsMetricState };`, context);
  return { client: context.__test, context };
}

test('operations overview keeps missing network samples visible as waiting', () => {
  const { client } = loadOpsOverview();
  assert.equal(client.opsNetworkText({ networkRxRate: null, networkTxRate: null }), '等待采样');
  assert.equal(client.opsNetworkText({ networkRxRate: 12.5, networkTxRate: null }), '12.5 B/s / --');
  assert.equal(client.opsNetworkText(null), '--');
});

test('operations overview does not report healthy before the first sample', () => {
  const { client, context } = loadOpsOverview();
  assert.equal(client.opsRiskLevel(null).label, '等待采样');
  assert.equal(client.opsRiskLevel({ cpuPercent: null, memoryPercent: null, diskPercent: null }).label, '等待采样');
  context.AppState.connected = false;
  assert.equal(client.opsRiskLevel(null).label, '未连接');
});

test('operations overview labels present metrics as sampled instead of missing', () => {
  const { client } = loadOpsOverview();
  assert.equal(client.opsMetricState(2.4, '2026-08-11T08:00:00.000Z'), '实时采样');
  assert.equal(client.opsMetricState(null, '2026-08-11T08:00:00.000Z'), '等待采样');
});
