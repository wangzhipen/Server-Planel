const test = require('node:test');
const assert = require('node:assert/strict');

const { parseMonitorOutput, monitorCommandForPlatform } = require('../monitor-stats');

test('monitor parser extracts chartable CPU, memory, disk and load samples', () => {
  const sample = [
    '__CPU__', 'Cpu(s):  10.0 us, 2.0 sy, 0.0 ni, 88.0 id, 0.0 wa, 0.0 hi, 0.0 si, 0.0 st',
    '__MEM__', 'Mem:  16000 6400 9600 100 1200 9000 200',
    '__DISK__', '/dev/sda1 100000 42000 58000 42% /',
    '__UPTIME__', 'up 3 days, 2 hours, 10 minutes',
    '__PROCESSES__', '127',
    '__LOAD__', '1.23 0.87 0.64 2/300 12345',
    '__NETWORK__', 'lo: 9000 0 0 0 0 0 0 0 9000 0 0 0 0 0 0 0', 'eth0: 1000 0 0 0 0 0 0 0 2000 0 0 0 0 0 0 0',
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

test('monitor parser omits network counters when no physical interface is available', () => {
  const stats = parseMonitorOutput(['__NETWORK__', 'lo: 9000 0 0 0 0 0 0 0 9000 0 0 0 0 0 0 0'].join('\n'));
  assert.equal(stats.networkRxBytes, null);
  assert.equal(stats.networkTxBytes, null);
});

test('monitor parser accepts BusyBox top CPU labels', () => {
  const sample = ['__CPU__', 'CPU: 12% usr 3% sys 0% nic 85% idle 0% io 0% irq 0% sirq', '__MEM__', 'Mem: 1000 250 750 0 0 0 0', '__DISK__', '/dev/vda1 100 25 75 25% /'].join('\n');
  const stats = parseMonitorOutput(sample);
  assert.equal(stats.cpuPercent, '15.0');
  assert.equal(stats.memoryPercent, '25.0');
  assert.equal(stats.diskPercent, 25);
});

test('monitor parser supports Windows Server samples over PowerShell SSH', () => {
  const sample = ['__PLATFORM__:windows', '__CPU__', '17', '__MEM__', '16777216 4194304', '__DISK__', '1000000000 250000000', '__UPTIME__', '7200', '__PROCESSES__', '128', '__LOAD__', '__NETWORK__', '1000 2000', '3000 4000'].join('\n');
  const stats = parseMonitorOutput(sample);
  assert.equal(stats.cpuPercent, '17.0');
  assert.equal(stats.memoryPercent, '75.0');
  assert.equal(stats.diskPercent, 75);
  assert.equal(stats.networkRxBytes, 4000);
  assert.equal(stats.networkTxBytes, 6000);
  assert.match(monitorCommandForPlatform('windows'), /Get-CimInstance/);
});
