'use strict';

/** V1.5 browser task center contract without a browser dependency. */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

test('software client creates durable tasks and reloads task details through shared HTTP helpers', () => {
  const software = read('js/software.js'); const index = read('index.html');
  assert.match(software, /http\.post\('\/api\/software\/tasks'/);
  assert.match(software, /http\.get\(`\/api\/software\/tasks\?/);
  assert.match(software, /\/api\/software\/tasks\/\$\{encodeURIComponent\(taskId\)\}\/logs/);
  assert.match(software, /taskDetailRequest/);
  assert.match(software, /taskId !== softwareState\.selectedTaskId/);
  assert.doesNotMatch(software, /ws\.send\(JSON\.stringify\(\{ type: 'init', \.\.\.payload, connectionTicket \}\)/);
  assert.match(index, /id="softwareTaskList"/);
  assert.match(index, /id="softwareTaskOutput"/);
});
