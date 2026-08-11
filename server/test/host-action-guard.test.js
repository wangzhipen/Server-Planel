'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { createHostActionGuard } = require('../../js/host-action-guard');

test('concurrent actions for one host share a single connection test', async () => {
  const guard = createHostActionGuard();
  let calls = 0;
  let release;
  const pending = new Promise(resolve => { release = resolve; });
  const task = async () => { calls += 1; await pending; return 'connected'; };
  const first = guard.run('host-1', task);
  const second = guard.run('host-1', task);
  assert.equal(calls, 1);
  assert.equal(first, second);
  release();
  assert.deepEqual(await Promise.all([first, second]), ['connected', 'connected']);
});
