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

function loadBuiltInModules() {
  const context = { console, globalThis: {}, window: undefined };
  vm.runInNewContext(read('js/core/module-registry.js'), context);
  vm.runInNewContext(read('js/core/panel-modules.js'), context);
  context.globalThis.initPanelFramework();
  return context.globalThis.PanelModuleRegistry.list();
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
  for (const script of ['js/core/module-registry.js', 'js/core/ui-components.js', 'js/core/host-context.js', 'js/core/host-selector.js', 'js/core/panel-router.js', 'js/core/panel-navigation.js', 'js/core/panel-modules.js']) assert.match(index, new RegExp(`script src="${script.replace(/[.*+?^${}()|[\\]\\\\]/g, '\\\\$&')}"`));
  assert.ok(index.indexOf('js/core/module-registry.js') < index.indexOf('js/core/panel-router.js'));
  assert.ok(index.indexOf('js/core/panel-router.js') < index.indexOf('js/core/panel-modules.js'));
  assert.ok(index.indexOf('js/core/panel-modules.js') < index.indexOf('js/core/panel-navigation.js'));
  assert.match(index, /id="panelNavigation"/);
  assert.match(index, /id="globalHostSelector"/);
  assert.match(read('js/app.js'), /PanelRouter\.navigate/);
  assert.doesNotMatch(read('js/app.js'), /legacySwitchTab/);
});

test('V2.0 module definitions use lifecycle adapters and keep shared legacy panels explicit', () => {
  const modules = read('js/core/panel-modules.js');
  assert.match(modules, /TransferCenter\.activate\(\)/);
  assert.match(modules, /TransferCenter\.deactivate\(\)/);
  assert.match(modules, /\['tasks'.*'software'\]/);
  assert.match(modules, /\['transfers'.*'admin'\]/);
  assert.match(modules, /\['alerts'.*'monitor'\]/);
  assert.match(modules, /\['ai'.*'settings'\]/);
});

test('V2.0 built-in routes always activate an existing panel container', () => {
  const index = read('index.html');
  const panelIds = new Set([...index.matchAll(/id="(panel-[a-z0-9-]+)"/g)].map(match => match[1]));
  const modules = loadBuiltInModules();
  for (const module of modules) assert.ok(panelIds.has(module.panelId), `${module.route} references missing ${module.panelId}`);
  assert.equal(modules.find(module => module.route === 'connect').panelId, 'panel-connect');
});

test('HostStore refresh notifies shared HostContext consumers after loading server hosts', () => {
  const hosts = read('js/hosts.js');
  assert.match(hosts, /this\.serverHosts = Array\.isArray\(data\.hosts\) \? data\.hosts : \[\];\s*EventBus\.emit\('hosts:changed', this\.serverHosts\)/);
});

test('V2.0 browser-core files do not assume lexical globals are window properties', () => {
  for (const file of ['js/core/host-context.js', 'js/core/panel-router.js', 'js/core/panel-navigation.js', 'js/core/panel-modules.js']) {
    const source = read(file);
    assert.doesNotMatch(source, /root\.\$\$|root\.\$\?|root\.AppState|root\.HostStore|root\.TransferCenter/);
  }
});

test('V2.0 documentation keeps the product positioned for individuals and small teams', () => {
  const docs = read('docs/v2.0-modular-panel.md');
  assert.match(docs, /individuals and small teams/);
  assert.match(docs, /No arbitrary shell/);
  assert.match(docs, /Database migration: none/);
});
