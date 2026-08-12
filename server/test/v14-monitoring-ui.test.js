'use strict';

/** V1.4 monitor UI contract for server-backed historical analysis. */
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..');
const index = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
const monitor = fs.readFileSync(path.join(root, 'js', 'monitor.js'), 'utf8');

test('monitor UI exposes bounded history ranges and host-scoped resource analysis', () => {
  for (const range of ['realtime', '1h', '6h', '24h', '7d']) assert.match(index, new RegExp(`data-monitor-range="${range}"`));
  for (const target of ['monitorSummaryGrid', 'monitorDiskRanking', 'monitorCpuProcesses', 'monitorMemoryProcesses', 'monitorEvents']) assert.match(index, new RegExp(`id="${target}"`));
  assert.match(monitor, /\/api\/hosts\/\$\{encodeURIComponent\(hostId\)\}\/monitor\/history\?range=/);
  assert.match(monitor, /\/api\/hosts\/\$\{encodeURIComponent\(hostId\)\}\/monitor\/processes\?sort=cpu&limit=10/);
  assert.match(monitor, /累计 CPU/);
  assert.match(monitor, /generation !== MonitorState\.generation \|\| hostId !== monitorHostId\(\)/);
});
