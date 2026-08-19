'use strict';

/** V3.1 canonical MonitoringSample public contract. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { normalizeMonitoringSample } = require('../services/monitoring-sample');
const { safeMetrics } = require('../repositories/agent-repository');
const { resolveCurrentSample } = require('../routes/monitoring');
const fs = require('node:fs');
const path = require('node:path');

test('MonitoringSample normalizes SSH, Agent and Windows fields to one schema', () => {
  const sample = normalizeMonitoringSample({ hostId: 'host-1', collectorType: 'agent', sampledAt: '2026-08-14T00:00:00Z', hostname: 'win-1', os: 'Windows', osVersion: '11', cpuPercent: 35, memoryTotalBytes: 1000, memoryUsedBytes: 400, disks: [{ drive: 'C:', total: 100, used: 20, free: 80, usage: 20 }], networks: [{ name: 'Ethernet', addresses: ['192.0.2.10'], rxBytesPerSec: 10, txBytesPerSec: 20 }], processTop: [{ Id: 4, ProcessName: 'System', WorkingSet64: 1024 }] });
  assert.equal(sample.source, 'agent');
  assert.equal(sample.system.hostname, 'win-1');
  assert.equal(sample.cpu.usage, 35);
  assert.equal(sample.memory.usage, null);
  assert.equal(sample.disks[0].mount, 'C:');
  assert.equal(sample.networks[0].interface, 'Ethernet');
  assert.equal(sample.processes[0].pid, 4);
  assert.equal(sample.networks.some(item => item.interface === 'lo'), false);
});

test('unsupported metrics remain null instead of becoming zero or undefined', () => {
  const sample = normalizeMonitoringSample({ source: 'agent', disks: [{ mount: 'D:' }] });
  assert.equal(sample.cpu.usage, null);
  assert.equal(sample.memory.total, null);
  assert.equal(sample.disks[0].usage, null);
  assert.equal(sample.cpu.perCore.length, 0);
});

test('Agent repository retains canonical resource metrics from heartbeat payloads', () => {
  const sample = safeMetrics({
    hostname: 'agent-host', cpuPercent: 12.5, memoryPercent: 45,
    disks: [{ mountPoint: '/', totalBytes: 1000, usedBytes: 400, freeBytes: 600, usagePercent: 40 }],
    networks: [{ interface: 'eth0', rxBytesPerSec: 100, txBytesPerSec: 50 }],
    processTop: [{ pid: 10, name: 'node', cpuPercent: 3, memoryBytes: 2048 }],
  });
  assert.equal(sample.cpu.usage, 12.5);
  assert.equal(sample.disks[0].mount, '/');
  assert.equal(sample.networks[0].interface, 'eth0');
  assert.equal(sample.processes[0].name, 'node');
});

test('Agent current monitoring uses the latest canonical heartbeat sample', () => {
  const current = resolveCurrentSample(
    { id: 'host-agent', connectionMode: 'agent' },
    { metrics: safeMetrics({ cpuPercent: 9, disks: [{ mountPoint: '/', totalBytes: 100, usedBytes: 20, freeBytes: 80, usagePercent: 20 }] }) },
    { cpu: { usage: 99 }, disks: [] },
  );
  assert.equal(current.cpu.usage, 9);
  assert.equal(current.disks[0].mount, '/');
});

test('Linux Agent collector remains compatible with Python 3.6 and publishes resource detail', () => {
  const installer = fs.readFileSync(path.join(__dirname, '..', 'agent-installer.js'), 'utf8');
  assert.doesNotMatch(installer, /capture_output=True|\btext=True/);
  assert.match(installer, /'networks': networks/);
  assert.match(installer, /'cpuUser': cpu_user/);
  assert.match(installer, /'readBytesPerSec': disk_rates\[2\]/);
  assert.match(installer, /'swapTotalBytes': swap_total/);
});

test('Agent WebSocket clears the connection timeout after a successful handshake', () => {
  const runtime = fs.readFileSync(path.join(__dirname, '..', 'agent-runtime.py'), 'utf8');
  assert.match(runtime, /self\.sock\.settimeout\(None\)/);
});
