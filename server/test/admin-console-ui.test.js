'use strict';

const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const test = require('node:test');
const assert = require('node:assert/strict');

function loadAdminConsole(httpGet) {
  const elements = new Map();
  const context = {
    AppState: { token: '', username: '', authGeneration: 0, isAuthenticated: true, connected: false, sshConfig: {} },
    HostStore: { list: () => [] },
    TerminalTabs: { sessions: [] },
    http: { get: httpGet },
    EventBus: { on: () => {} },
    showToast: () => {},
    showModal: () => {},
    clearAuthState: () => {},
    changePanelPassword: () => {},
    switchTab: () => {},
    escapeHtml: value => String(value),
    formatTime: value => String(value || ''),
    atob: value => Buffer.from(value, 'base64').toString('binary'),
    document: { querySelector: selector => elements.get(selector) || null },
  };
  context.$ = selector => context.document.querySelector(selector);
  vm.runInNewContext(`${fs.readFileSync(path.join(__dirname, '../../js/admin-console.js'), 'utf8')}\n;globalThis.__adminConsoleTest = { AdminConsoleState, adminSessionLabel, loadAdminConsole };`, context);
  return { ...context.__adminConsoleTest, context, elements };
}

test('admin console does not apply an overview response from an older login generation', async () => {
  let resolveRequest;
  const client = loadAdminConsole(() => new Promise(resolve => { resolveRequest = resolve; }));
  client.elements.set('#btnRefreshAdmin', { disabled: false });

  const pending = client.loadAdminConsole();
  client.context.AppState.authGeneration = 1;
  resolveRequest({ account: { username: 'previous-user' }, panel: {}, audit: {} });
  await pending;

  assert.equal(client.AdminConsoleState.data, null);
  assert.equal(client.elements.get('#btnRefreshAdmin').disabled, true);
});

test('admin console describes an active session without exposing the token', () => {
  const client = loadAdminConsole(async () => ({}));
  const expiresAt = Math.floor(Date.now() / 1000) + 3600;
  const token = `header.${Buffer.from(JSON.stringify({ exp: expiresAt })).toString('base64url')}.signature`;
  assert.match(client.adminSessionLabel(token), /^剩余 /);
});
