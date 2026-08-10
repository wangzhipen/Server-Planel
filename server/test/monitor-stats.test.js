const test = require('node:test');
const assert = require('node:assert/strict');

const { parseMonitorOutput } = require('../monitor-stats');

test('monitor parser extracts chartable CPU, memory, disk and load samples', () => {
  const sample = [
    '__CPU__', 'Cpu(s):  10.0 us, 2.0 sy, 0.0 ni, 88.0 id, 0.0 wa, 0.0 hi, 0.0 si, 0.0 st',
    '__MEM__', 'Mem:  16000 6400 9600 100 1200 9000 200',
    '__DISK__', '/dev/sda1 100000 42000 58000 42% /',
    '__UPTIME__', 'up 3 days, 2 hours, 10 minutes',
    '__PROCESSES__', '127',
    '__LOAD__', '1.23 0.87 0.64 2/300 12345',
    '__NETWORK__', 'eth0: 1000 0 0 0 0 0 0 0 2000 0 0 0 0 0 0 0',
  ].join('\n');
  const stats = parseMonitorOutput(sample);
  assert.equal(stats.cpuPercent, '12.0');
  assert.equal(stats.memoryPercent, '40.0');
  assert.equal(stats.diskPercent, 42);
  assert.equal(stats.processes, '127');
  assert.equal(stats.load1, '1.23');
  assert.equal(stats.networkRxBytes, 1000);
  assert.equal(stats.networkTxBytes, 2000);
});
