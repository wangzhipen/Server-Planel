'use strict';

/** V1.4 collector output contracts that differ between Linux and Windows. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { MonitoringCollector } = require('../services/monitoring-collector');

test('Windows process CPU time is not exposed as a CPU percentage', async () => {
  const collector = new MonitoringCollector({
    sshCommand: async () => ({ code: 0, stdout: '[{"Id":17,"ProcessName":"node","CPU":42.5,"WorkingSet64":1048576}]' }),
  });
  const rows = await collector.processes({ platform: 'windows' }, { sort: 'cpu', limit: 10 });
  assert.deepEqual(rows, [{ pid: 17, name: 'node', user: null, cpuPercent: null, cpuSeconds: 42.5, memoryPercent: null, memoryBytes: 1048576 }]);
});
