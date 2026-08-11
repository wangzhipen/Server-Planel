const test = require('node:test');
const assert = require('node:assert/strict');
const { listBundles, buildBundlePlan } = require('../software/bundles');

test('production software bundles expose safe sequential plans', () => {
  const bundles = listBundles();
  assert.ok(bundles.some(bundle => bundle.id === 'lnmp'));
  assert.ok(bundles.some(bundle => bundle.id === 'lntp'));
  assert.ok(bundles.some(bundle => bundle.id === 'latp'));
  const plan = buildBundlePlan({ bundleId: 'lnmp', version: 'stable', targetDir: '/opt/apps' });
  assert.deepEqual(plan.steps.map(step => step.softwareId), ['nginx', 'php', 'mysql']);
  assert.ok(plan.steps.every(step => step.version === 'system'));
  const ltsPlan = buildBundlePlan({ bundleId: 'lntp', version: 'common-lts', targetDir: '/opt/apps' });
  assert.deepEqual(ltsPlan.steps.map(step => `${step.softwareId}:${step.version}`), ['nginx:1.24', 'tomcat:10.1', 'postgresql:16']);
  assert.throws(() => buildBundlePlan({ bundleId: 'lnmp', targetDir: '/tmp;reboot' }), /部署目录无效/);
  assert.throws(() => buildBundlePlan({ bundleId: 'lnmp', targetDir: '/opt/\u0000apps' }), /部署目录无效/);
});

test('k3s bundle is explicit about official installer prerequisites', () => {
  const plan = buildBundlePlan({ bundleId: 'k3s-single', version: 'v1.36.1+k3s1', targetDir: '/opt/k3s' });
  assert.equal(plan.installMode, 'official-installer');
  assert.ok(plan.requires.length > 0);
});
