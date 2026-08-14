'use strict';

/** V3.0.8 browser authentication and Host bootstrap regression tests. */
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const vm = require('vm');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

test('login hydrates canonical identity and Hosts before mounting authenticated modules', async () => {
  const calls = [];
  const overlay = { classList: { remove: () => calls.push('overlay') } };
  const context = {
    console,
    AppState: { token: '', username: '', currentUser: null, authStatus: 'unauthenticated', isAuthenticated: false },
    APP_CONFIG: { auth: { storageKey: 'token' } },
    sessionStorage: { setItem: () => calls.push('store') },
    http: {
      post: async () => { calls.push('login'); return { token: 'jwt', username: 'member' }; },
      get: async () => { calls.push('me'); return { id: 'user-1', username: 'member', role: 'member' }; },
    },
    HostStore: { migrateLegacy: () => calls.push('migrate'), refreshServer: async () => calls.push('hosts') },
    HostContext: { setLoading: () => calls.push('loading'), bootstrap: () => calls.push('context'), setError() {} },
    EventBus: { emit: () => calls.push('event') },
    $: () => overlay,
    renderHostList: () => calls.push('render'),
    initAuthenticatedApplication: async () => calls.push('modules'),
  };
  vm.createContext(context);
  vm.runInContext(read('js/auth.js'), context);
  await context.loginPanel('member', 'secret');
  assert.deepEqual(JSON.parse(JSON.stringify(context.AppState.currentUser)), { id: 'user-1', username: 'member', role: 'member' });
  assert.ok(calls.indexOf('me') < calls.indexOf('hosts'));
  assert.ok(calls.indexOf('hosts') < calls.indexOf('context'));
  assert.ok(calls.indexOf('context') < calls.indexOf('modules'));
});

test('HostContext falls back from an unauthorized URL Host to the first accessible Host', () => {
  const context = {
    console,
    AppState: { activeHostId: '' },
    HostStore: { list: () => [{ id: 'host-b', name: 'B' }] },
    EventBus: { on() {}, emit() {} },
    globalThis: { location: { hash: '#/monitor?hostId=host-a' } },
    window: undefined,
  };
  vm.createContext(context);
  vm.runInContext(read('js/core/host-context.js'), context);
  context.globalThis.HostContext.init().bootstrap();
  assert.equal(context.globalThis.HostContext.getCurrentHostId(), 'host-b');
  assert.equal(context.AppState.activeHostId, 'host-b');
});

test('HostStore ignores an old user request after authentication generation changes', async () => {
  let resolveOld;
  let request = 0;
  const oldResponse = new Promise(resolve => { resolveOld = resolve; });
  const events = [];
  const context = {
    console,
    AppState: { isAuthenticated: true, authGeneration: 0, username: 'first' },
    http: { get: async () => (++request === 1 ? oldResponse : { hosts: [{ id: 'new-host' }] }) },
    EventBus: { emit: (_name, value) => events.push(value) },
    createHostActionGuard: () => ({}),
    HostModel: { sortHosts: rows => rows },
    localStorage: { getItem: () => null, setItem() {} },
    globalThis: {},
  };
  vm.createContext(context);
  vm.runInContext(`${read('js/hosts.js')}\n;globalThis.__HostStore = HostStore;`, context);
  const store = context.globalThis.__HostStore;
  const old = store.refreshServer();
  context.AppState.authGeneration = 1;
  store.reset();
  await store.refreshServer();
  resolveOld({ hosts: [{ id: 'old-host' }] });
  await old;
  assert.deepEqual(Array.from(store.serverHosts, host => host.id), ['new-host']);
  assert.deepEqual(Array.from(events.at(-1), host => host.id), ['new-host']);
});

test('application startup awaits authentication before authenticated feature initialization', () => {
  const source = read('js/app.js');
  assert.match(source, /await initAuth\(\);\s*if \(AppState\.isAuthenticated\) await initAuthenticatedApplication\(\)/);
  assert.match(source, /EventBus\.on\('auth:changed', \(\) => updateConnIndicator\(AppState\.connected\)\)/);
});

test('shared Host selector reads lexical browser globals and follows HostContext', () => {
  const listeners = {};
  const target = {
    value: '', disabled: true, innerHTML: '',
    addEventListener() {},
  };
  const context = {
    HostStore: { list: () => [{ id: 'host-b', name: 'Agent B', host: '10.0.0.8', connectionMode: 'agent', connectionStatus: 'online' }] },
    AppState: { isAuthenticated: true, activeHostId: 'host-b' },
    EventBus: { on: (name, fn) => { listeners[name] = fn; } },
    globalThis: {
      $: () => target,
      escapeHtml: value => String(value),
      HostContext: { getCurrentHostId: () => 'host-b' },
      document: { querySelectorAll: () => [] },
    },
    window: undefined,
  };
  context.globalThis.AppState = undefined;
  vm.createContext(context);
  vm.runInContext(read('js/core/host-selector.js'), context);
  context.globalThis.PanelHostSelector.init();
  assert.equal(target.disabled, false);
  assert.match(target.innerHTML, /Agent B/);
  assert.equal(target.value, 'host-b');
  assert.deepEqual(Object.keys(listeners).sort(), ['auth:changed', 'connection:changed', 'host:changed', 'hosts:changed']);
});

test('restored JWT hydrates lexical HostStore before revealing the application', async () => {
  const calls = [];
  const overlay = { classList: { add() {}, remove: () => calls.push('reveal') } };
  const authForm = { addEventListener() {} };
  const context = {
    console,
    AppState: { token: '', username: '', currentUser: null, authStatus: 'unauthenticated', isAuthenticated: false, connected: false },
    APP_CONFIG: { auth: { storageKey: 'token' } },
    sessionStorage: { getItem: () => 'restored-jwt', removeItem() {} },
    http: { get: async () => { calls.push('me'); return { id: 'user-1', username: 'admin', role: 'admin' }; } },
    hostStoreMock: { migrateLegacy: () => calls.push('migrate'), refreshServer: async () => calls.push('hosts') },
    HostContext: { setLoading: () => calls.push('loading'), bootstrap: () => calls.push('context') },
    EventBus: { emit: () => calls.push('event') },
    $: selector => selector === '#authForm' ? authForm : overlay,
    updateConnIndicator() {},
    renderHostList: () => calls.push('render'),
    globalThis: {},
  };
  vm.createContext(context);
  vm.runInContext(`const HostStore = hostStoreMock;\n${read('js/auth.js')}`, context);
  assert.equal(await context.initAuth(), true);
  assert.ok(calls.indexOf('me') < calls.indexOf('hosts'));
  assert.ok(calls.indexOf('hosts') < calls.indexOf('context'));
  assert.ok(calls.indexOf('context') < calls.indexOf('reveal'));
});

test('failed identity bootstrap clears the provisional login token', async () => {
  const removed = [];
  const context = {
    console,
    AppState: { token: '', username: '', currentUser: null, authStatus: 'unauthenticated', isAuthenticated: false, authGeneration: 0, activeUploads: new Map(), sshConfig: {}, files: [] },
    APP_CONFIG: { auth: { storageKey: 'token' } },
    sessionStorage: { setItem() {}, removeItem: key => removed.push(key) },
    http: { post: async () => ({ token: 'provisional' }), get: async () => { throw new Error('identity unavailable'); } },
    EventBus: { emit() {} },
    $: () => ({ classList: { add() {}, remove() {} } }),
    document: { getElementById: () => null },
    globalThis: {},
  };
  context.globalThis = context;
  vm.createContext(context);
  vm.runInContext(read('js/auth.js'), context);
  await assert.rejects(context.loginPanel('member', 'secret'), /identity unavailable/);
  assert.equal(context.AppState.authStatus, 'unauthenticated');
  assert.equal(context.AppState.token, '');
  assert.deepEqual(removed, ['panel_ai_api_keys', 'panel_ai_api_key', 'token']);
});
