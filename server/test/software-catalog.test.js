const test = require('node:test');
const assert = require('node:assert/strict');

const { listSoftware, getSoftware } = require('../software/catalog');

test('software catalog exposes required services with current and common versions', () => {
  const catalog = listSoftware();
  const requiredIds = ['php', 'java', 'python', 'nginx', 'mysql', 'postgresql', 'redis', 'rabbitmq', 'tomcat'];

  assert.deepEqual(requiredIds.filter(id => !catalog.some(item => item.id === id)), []);
  for (const id of requiredIds) {
    const item = getSoftware(id);
    assert.ok(item.versions.length >= 3, `${id} should expose at least three versions`);
    assert.ok(item.versions.includes(item.defaultVersion), `${id} should identify a default version`);
  }
});

test('software catalog returns defensive copies and rejects unknown software', () => {
  const first = listSoftware();
  first[0].versions.push('mutated');

  assert.equal(listSoftware()[0].versions.includes('mutated'), false);
  assert.equal(getSoftware('does-not-exist'), null);
});
