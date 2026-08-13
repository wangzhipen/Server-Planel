'use strict';

/** Regression coverage for the Agent status button connection-mode dispatch. */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');
const vm = require('node:vm');
const HostModel = require('../../js/host-model');

const connectionSource = fs.readFileSync(path.join(__dirname, '../../js/connection.js'), 'utf8');

function input(value = '') {
  return { value, disabled: false, style: {}, className: '', textContent: '' };
}

test('Agent status click never falls through to the direct draft SSH endpoint', async () => {
  const nodes = {
    sshHost: input('192.168.64.126'),
    sshPort: input('22'),
    sshUser: input('agent'),
    sshPass: input(''),
    sshPrivateKey: input(''),
    sshPlatform: input('linux'),
    sshEnvironment: input('physical'),
    sshMonitorBackend: input('auto'),
    sshDesktopPort: input('3389'),
    sshHostName: input('lab-agent'),
    connResult: input(),
    connIndicator: input(),
    btnTestConn: input(),
  };
  const requests = [];
  const savedAgent = {
    id: 'agent-host-1',
    host: '192.168.64.126',
    port: 22,
    username: 'agent',
    connectionMode: 'agent',
  };
  const context = {
    console,
    encodeURIComponent,
    setTimeout,
    clearTimeout,
    window: {},
    document: {
      hidden: false,
      // Simulate a stale presentation class while application state is already Agent.
      querySelector: () => ({ dataset: { connectionMode: 'direct' } }),
      querySelectorAll: () => [],
    },
    $: selector => nodes[selector.replace(/^#/, '').split(' ')[0]] || null,
    AppState: {
      connectionMode: 'agent',
      activeHostId: savedAgent.id,
      sshConfig: {},
      isAuthenticated: true,
      connected: false,
    },
    HostModel,
    HostStore: {
      list: () => [savedAgent],
      refreshServer: async () => [savedAgent],
    },
    http: {
      post: async (url, body) => {
        requests.push({ url, body });
        return { success: true, message: 'Agent online' };
      },
    },
    EventBus: { emit() {} },
    PanelRouter: { current: () => ({ route: 'connect' }) },
    showToast() {},
    updateConnIndicator() {},
    updateUploadAvailability() {},
    renderHostList() {},
  };
  context.window = context;
  vm.runInNewContext(
    `${connectionSource}\n;globalThis.__connectionTest = { testConnection, AgentStatusPolling };`,
    context,
  );
  context.renderAgentStatus = () => {};
  context.__connectionTest.AgentStatusPolling.start = () => {};

  await context.__connectionTest.testConnection();

  assert.deepEqual(requests.map(item => item.url), ['/api/hosts/agent-host-1/test']);
  assert.equal(requests.some(item => item.url === '/api/hosts/test-connection'), false);
});
