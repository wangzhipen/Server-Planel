'use strict';

/** Executes the WebShell entry path to catch runtime-only Host session regressions. */
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

test('connectShell creates a Host-bound session without reading an undeclared session', async () => {
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'terminal.js'), 'utf8');
  const elements = new Map();
  const element = id => {
    if (!elements.has(id)) elements.set(id, { id, disabled: false, style: {}, appendChild() {}, setAttribute() {}, className: '', textContent: '', value: '14' });
    return elements.get(id);
  };
  const sessions = [];
  const context = {
    AppState: { activeHostId: 'host-1', sshConfig: {}, isAuthenticated: true },
    APP_CONFIG: { terminal: { maxSessions: 5, quickCommands: [] } },
    TerminalTabs: {
      sessions,
      active: () => sessions.at(-1),
      create(cfg) { const session = { id: 'session-1', cfg, reconnectAttempts: 0, status: 'new', manual: false, term: { writeln() {}, hasSelection: () => false } }; sessions.push(session); return session; },
      render() {}, close() {},
    },
    HostStore: { issueTicket: async () => 'terminal-ticket' },
    http: { post: async () => ({ ticket: 'ws-ticket' }) },
    WebSocket: class { static OPEN = 1; constructor() { this.readyState = 0; } send() {} close() {} },
    Terminal: function () {}, FitAddon: { FitAddon: function () {} },
    document: { createElement: () => ({ style: {}, dataset: {} }), querySelector: () => null, addEventListener() {}, fullscreenElement: null },
    navigator: { clipboard: { writeText: async () => {} } },
    URL: { createObjectURL: () => '', revokeObjectURL() {} }, Blob: function () {},
    $: selector => element(selector.replace(/^#/, '')),
    escapeHtml: value => String(value), showToast() {}, requestAnimationFrame: callback => callback(),
    isConnectionTicketFresh: () => true, ensureSavedHostConnection: async () => {},
    setInterval, clearInterval, setTimeout, clearTimeout, console,
  };
  vm.runInNewContext(`${source}\n;globalThis.__terminalTest = { connectShell };`, context);
  context.openSessionTerminal = () => {};
  context.connectSession = () => {};
  await context.__terminalTest.connectShell({ hostId: 'host-1', host: 'server.example', port: 22, username: 'root', platform: 'linux' });
  assert.equal(sessions.length, 1);
  assert.equal(sessions[0].cfg.hostId, 'host-1');
  assert.equal(sessions[0].cfg.connectionTicket, '');
});

test('Agent Host WebShell opens without requesting a Direct connection ticket', async () => {
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'terminal.js'), 'utf8');
  assert.match(source, /if \(session\.cfg\.hostId\) \{[\s\S]*connectionMode !== 'agent'[\s\S]*issueTicket\(session\.cfg\.hostId, 'terminal'\)[\s\S]*\} else if \(!isConnectionTicketFresh\(\)\)/);
});
