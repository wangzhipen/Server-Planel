'use strict';

/** V1.6 SFTP coordinator contracts for temporary path isolation and configured progress persistence. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { remoteTempPath } = require('../services/transfer-coordinator');

test('SFTP transfer temporary path is isolated by task ID and preserves the final directory', () => {
  const first = remoteTempPath('/srv/releases', 'api.tar.gz', 'task-a');
  const second = remoteTempPath('/srv/releases', 'api.tar.gz', 'task-b');
  assert.equal(first, '/srv/releases/.api.tar.gz.panel-transfer-task-a.part');
  assert.notEqual(first, second);
  assert.equal(first.includes('..'), false);
});
