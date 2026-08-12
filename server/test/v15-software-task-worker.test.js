'use strict';

/** V1.5 software task worker lifecycle and host concurrency contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const { SoftwareTaskWorker, redactOutput } = require('../services/software-task-worker');

function task(id, hostId) { return { id, hostId, operation: 'install', software: 'redis', version: '7.4', options: { targetDir: '/opt/apps' }, timeoutSeconds: 60 }; }

test('software worker observes global and Host concurrency while completing tasks', async () => {
  const pending = [task('a1', 'host-a'), task('a2', 'host-a'), task('b1', 'host-b')]; const claimed = []; const finished = [];
  const tasks = {
    recoverInterrupted: async () => 0,
    claimNext: async ({ excludedHostIds }) => { const index = pending.findIndex(item => !excludedHostIds.includes(item.hostId)); if (index < 0) return null; const item = pending.splice(index, 1)[0]; claimed.push(item); return item; },
    updateProgress: async () => {}, appendLog: async () => {}, get: async () => ({ cancelRequested: false }), finish: async (id, result) => finished.push([id, result]),
  };
  let active = 0; let maximum = 0;
  const worker = new SoftwareTaskWorker({ tasks, hosts: { get: async id => ({ id, enabled: true, os: 'linux' }) }, resolveHostConnection: async () => ({ host: 'example.test', username: 'root', password: 'secret' }), settings: { get: async key => ({ value: key.includes('Concurrency') ? '2' : '60' }) }, preflight: async () => ({ plan: { script: 'safe-plan' } }), runCommand: async () => { active += 1; maximum = Math.max(maximum, active); await new Promise(resolve => setTimeout(resolve, 5)); active -= 1; return { code: 0 }; } });
  await worker.runOnce(); await Promise.allSettled([...worker.active.values()].map(item => item._promise)); await worker.runOnce(); await Promise.allSettled([...worker.active.values()].map(item => item._promise));
  assert.equal(maximum, 2); assert.deepEqual(finished.map(item => item[0]).sort(), ['a1', 'a2', 'b1']); assert.equal(claimed[0].hostId, 'host-a'); assert.equal(claimed[1].hostId, 'host-b');
});

test('software worker redacts known secret output before durable storage', () => {
  assert.equal(redactOutput('password=abc Authorization: Bearer token-value apiKey: secret'), 'password=[REDACTED] Authorization: Bearer [REDACTED] apiKey: [REDACTED]');
});

test('software worker records a shutdown interruption as failed instead of user cancellation', async () => {
  const finished = [];
  const tasks = { updateProgress: async () => {}, appendLog: async () => {}, get: async () => ({ cancelRequested: false }), finish: async (id, result) => finished.push([id, result]) };
  let commandStarted;
  const commandStartedPromise = new Promise(resolve => { commandStarted = resolve; });
  const worker = new SoftwareTaskWorker({
    tasks,
    hosts: { get: async id => ({ id, enabled: true, os: 'linux' }) },
    resolveHostConnection: async () => ({ host: 'example.test', username: 'root', password: 'secret' }),
    settings: { get: async () => ({ value: '60' }) },
    preflight: async () => ({ plan: { script: 'safe-plan' } }),
    runCommand: async (_connection, _script, { signal }) => {
      commandStarted();
      return new Promise((resolve, reject) => signal.addEventListener('abort', () => reject(new Error('aborted')), { once: true }));
    },
  });
  const controller = new AbortController(); controller.shutdownRequested = false;
  const execution = worker.execute(task('shutdown-1', 'host-a'), controller, 60);
  await commandStartedPromise;
  controller.shutdownRequested = true;
  controller.abort();
  await execution;
  assert.equal(finished[0][1].status, 'failed');
  assert.equal(finished[0][1].errorCode, 'TASK_INTERRUPTED');
});
