'use strict';

const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

function loadRegistry() {
  const context = { console, globalThis: {}, window: undefined };
  vm.runInNewContext(read('js/core/module-registry.js'), context);
  return context.globalThis.PanelModuleRegistry;
}

test('V2.0 module registry protects duplicate ids and routes', () => {
  const registry = loadRegistry();
  const module = { id: 'docker', route: 'docker', mount() {}, unmount() {} };
  assert.equal(registry.register(module).route, 'docker');
  assert.throws(() => registry.register(module), /already registered/);
  assert.throws(() => registry.register({ ...module, id: 'docker-logs' }), /route already registered/);
  assert.equal(registry.byRoute('docker').id, 'docker');
  assert.equal(registry.byRoute('missing'), null);
});

test('V2.0 shell loads router, registry, context and shared host selector in order', () => {
  const index = read('index.html');
  for (const script of ['js/core/module-registry.js', 'js/core/ui-components.js', 'js/core/host-context.js', 'js/core/host-selector.js', 'js/core/panel-router.js', 'js/core/panel-modules.js']) assert.match(index, new RegExp(`script src="${script.replace(/[.*+?^${}()|[\\]\\\\]/g, '\\\\$&')}"`));
  assert.ok(index.indexOf('js/core/module-registry.js') < index.indexOf('js/core/panel-router.js'));
  assert.match(index, /id="globalHostSelector"/);
  assert.match(read('js/app.js'), /PanelRouter\.navigate/);
});

test('V2.0 documentation keeps the product positioned for individuals and small teams', () => {
  const docs = read('docs/v2.0-modular-panel.md');
  assert.match(docs, /individuals and small teams/);
  assert.match(docs, /No arbitrary shell/);
  assert.match(docs, /Database migration: none/);
});
