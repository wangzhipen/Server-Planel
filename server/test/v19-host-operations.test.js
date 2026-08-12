'use strict';

/** V1.9 Host Operations API safety and behavior contract. */
const assert = require('node:assert/strict');
const express = require('express');
const test = require('node:test');
const { HostOperationsService, LinuxHostOperationsAdapter } = require('../services/host-operations-service');
const { RemoteCommandExecutor } = require('../services/remote-command-executor');
const createHostOperationsRouter = require('../routes/host-operations');

function executorFrom(outputs) {
  const calls = [];
  return {
    calls,
    async run(_connection, command) {
      calls.push(command);
      const output = typeof outputs === 'function' ? outputs(command) : outputs.shift();
      return { code: 0, stdout: output || '', stderr: '', outputTruncated: false };
    },
  };
}

test('Linux adapter parses safe overview and never exposes raw shell configuration', async () => {
  const executor = executorFrom(['__HOSTNAME__\nweb-01\n__OS__\nUbuntu 24.04\n__KERNEL__\n6.8.0\n__ARCH__\nx86_64\n__UPTIME__\n120\n__CPU__\nAMD EPYC\n8\n__MEMORY__\n1000\n400']);
  const service = new HostOperationsService({ executor, adapterFactory: () => new LinuxHostOperationsAdapter() });
  const overview = await service.overview({ hostId: 'host-1', platform: 'linux' });
  assert.deepEqual(overview, { hostname: 'web-01', os: 'Ubuntu 24.04', kernel: '6.8.0', architecture: 'x86_64', uptimeSeconds: 120, cpu: { model: 'AMD EPYC', cores: 8 }, memory: { totalBytes: 1024000, availableBytes: 409600 } });
  assert.match(executor.calls[0], /hostname/);
  assert.doesNotMatch(executor.calls[0], /\$\{|request|password/i);
});

test('remote executor preserves exit status and configures independent stdout and stderr bounds', async () => {
  let options;
  const executor = new RemoteCommandExecutor({ sshCommand: async (_connection, _command, input) => { options = input; return { code: 9, stdout: 'abcdef', stderr: 'uvwxyz' }; }, stdoutBytes: 3, stderrBytes: 4 });
  const result = await executor.run({ host: 'test' }, 'fixed-command');
  assert.deepEqual(result, { code: 9, signal: null, stdout: 'abc', stderr: 'uvwx', outputTruncated: true });
  assert.equal(options.maxStdoutBytes, 3);
  assert.equal(options.maxStderrBytes, 4);
});

test('remote executor treats an absent exit status as failure', async () => {
  const executor = new RemoteCommandExecutor({ sshCommand: async () => ({ stdout: '', stderr: '' }) });
  assert.equal((await executor.run({}, 'fixed-command')).code, 1);
});

test('service operations reject injection and block protected services before SSH execution', async () => {
  const executor = executorFrom([]);
  const service = new HostOperationsService({ executor, adapterFactory: () => new LinuxHostOperationsAdapter() });
  await assert.rejects(() => service.serviceAction({ hostId: 'h', platform: 'linux' }, 'nginx;id', 'start'), error => error.code === 'SERVICE_NAME_INVALID');
  await assert.rejects(() => service.serviceAction({ hostId: 'h', platform: 'linux' }, 'sshd.socket', 'restart'), error => error.code === 'SERVICE_ACTION_INVALID');
  await assert.rejects(() => service.serviceAction({ hostId: 'h', platform: 'linux' }, 'sshd.service', 'stop'), error => error.code === 'SERVICE_ACTION_PROTECTED');
  assert.equal(executor.calls.length, 0);
});

test('service action requires post-action state verification', async () => {
  const executor = executorFrom(command => command.includes(' restart ') ? '' : 'ActiveState=failed\nSubState=failed\nLoadState=loaded\nDescription=NGINX\nId=nginx.service\n');
  const service = new HostOperationsService({ executor, adapterFactory: () => new LinuxHostOperationsAdapter() });
  await assert.rejects(() => service.serviceAction({ hostId: 'h', platform: 'linux' }, 'nginx.service', 'restart'), error => error.code === 'SERVICE_ACTION_FAILED');
});

test('process list filters in Node and termination protects PID 1 and protected names', async () => {
  const executor = executorFrom(command => command.includes('ps -eo') ? '1 root systemd 0.0 0.1 100\n33 root sshd 0.1 1.0 200\n44 app node 5.2 2.0 300\n' : '');
  const service = new HostOperationsService({ executor, adapterFactory: () => new LinuxHostOperationsAdapter() });
  const processes = await service.processes({ hostId: 'h', platform: 'linux' }, { search: 'node', sort: 'cpu', limit: 10 });
  assert.deepEqual(processes, [{ pid: 44, user: 'app', name: 'node', cpuPercent: 5.2, memoryPercent: 2, memoryBytes: 307200 }]);
  await assert.rejects(() => service.terminateProcess({ hostId: 'h', platform: 'linux' }, '1'), error => error.code === 'PROCESS_PROTECTED');
  await assert.rejects(() => service.terminateProcess({ hostId: 'h', platform: 'linux' }, '33'), error => error.code === 'PROCESS_PROTECTED');
  assert.doesNotMatch(executor.calls.join('\n'), /kill/);
});

test('process viewer retains its bounded 500-row contract when reusing the monitoring collector', async () => {
  let limit;
  const service = new HostOperationsService({ processCollector: { processes: async (_connection, input) => { limit = input.limit; return []; } } });
  await service.processes({ hostId: 'h', platform: 'linux' }, { limit: 500 });
  assert.equal(limit, 500);
});

test('service logs are bounded and redact credential-like values before returning to the client', async () => {
  const executor = executorFrom(['2026-08-12 token=secret-value ok\npassword: root-password']);
  const service = new HostOperationsService({ executor, adapterFactory: () => new LinuxHostOperationsAdapter() });
  const result = await service.serviceLogs({ hostId: 'h', platform: 'linux' }, 'nginx.service', 10);
  assert.deepEqual(result.lines, ['2026-08-12 token=[REDACTED] ok', 'password=[REDACTED]']);
});

async function withApi(run) {
  const audits = []; const calls = [];
  const app = express(); app.use(express.json()); app.use((req, _res, next) => { req.user = { username: 'admin' }; next(); });
  const operations = { overview: async () => ({ hostname: 'web' }), services: async () => [], serviceDetail: async () => ({ name: 'nginx.service' }), serviceAction: async (_connection, name, action) => { if (name === 'sshd' && action === 'stop') { const error = new Error('该关键服务不允许停止或重启'); error.code = 'SERVICE_ACTION_PROTECTED'; error.status = 403; throw error; } calls.push([name, action]); return { name, activeState: action === 'stop' ? 'inactive' : 'active' }; }, serviceLogs: async () => ({ lines: [] }), processes: async () => [], terminateProcess: async () => ({ terminated: true }), ports: async () => [] };
  app.use('/api', createHostOperationsRouter({ hosts: { get: async id => id === 'host-1' ? { id, enabled: true } : null }, resolveHostConnection: async id => ({ hostId: id, platform: 'linux' }), operations, writeAuditEntry: (...args) => audits.push(args) }));
  const server = await new Promise(resolve => { const item = app.listen(0, '127.0.0.1', () => resolve(item)); });
  const request = (url, options = {}) => fetch(`http://127.0.0.1:${server.address().port}/api${url}`, { headers: { 'content-type': 'application/json', ...(options.headers || {}) }, ...options }).then(async response => ({ status: response.status, body: await response.json() }));
  try { await run({ request, audits, calls }); } finally { await new Promise(resolve => server.close(resolve)); }
}

test('host operations HTTP API is Host-ID-only and audits sensitive actions without credentials', async () => {
  await withApi(async ({ request, audits, calls }) => {
    const rejected = await request('/hosts/host-1/services/nginx.service/start', { method: 'POST', body: JSON.stringify({ command: 'id', host: 'evil', password: 'secret' }) });
    assert.equal(rejected.status, 400);
    const protectedAction = await request('/hosts/host-1/services/sshd/stop', { method: 'POST', body: '{}' });
    assert.equal(protectedAction.status, 403);
    const rejectedRead = await request('/hosts/host-1/processes?command=id');
    assert.equal(rejectedRead.status, 400);
    const good = await request('/hosts/host-1/services/nginx.service/start', { method: 'POST', body: '{}' });
    assert.equal(good.status, 200); assert.deepEqual(calls, [['nginx.service', 'start']]);
    assert.equal(audits.at(-1)[4].action, 'service_start');
    assert.equal(JSON.stringify(audits).match(/password|secret|command/i), null);
  });
});
