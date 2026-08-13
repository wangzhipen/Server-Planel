'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

test('panel uses one documented token and component layer', () => {
  const css = read('css/v3.css');
  for (const token of ['--page-max', '--page-gutter', '--card-radius', '--card-shadow', '--control-height', '--table-row-height']) assert.match(css, new RegExp(token));
  for (const component of ['.ui-page-head', '.ui-toolbar', '.ui-subtabs', '.ui-status-badge', '.ui-pagination', '.ui-state']) assert.match(css, new RegExp(component.replace('.', '\\.')));
});

test('primary navigation contains only the nine product modules', () => {
  const modules = read('js/core/panel-modules.js');
  assert.match(modules, /const primaryNavigation = \['connect', 'terminal', 'monitor', 'files', 'upload', 'software', 'operations', 'logs', 'settings'\]/);
  assert.match(modules, /showInNavigation: primaryNavigation\.includes\(id\)/);
});

test('Host-scoped pages expose one global selector and readonly local context', () => {
  const html = read('index.html');
  assert.equal((html.match(/id="globalHostSelector"/g) || []).length, 1);
  for (const id of ['monitorHostSelect', 'softwareConnectionStatus', 'hostOperationsHost']) assert.match(html, new RegExp(`id="${id}"[^>]*hidden`));
  for (const scope of ['monitor', 'software', 'operations']) assert.match(html, new RegExp(`data-host-context-display="${scope}"`));
  const selector = read('js/core/host-selector.js');
  assert.match(selector, /connectionLabel/);
  assert.match(selector, /data-host-context-display/);
});

test('settings are grouped into General, Credentials, AI and Security tabs', () => {
  const html = read('index.html');
  for (const tab of ['general', 'credentials', 'ai', 'security']) {
    assert.match(html, new RegExp(`data-settings-tab="${tab}"`));
    assert.match(html, new RegExp(`data-settings-pane="${tab}"`));
  }
  assert.match(read('js/app.js'), /activateSettingsTab/);
});

test('desktop layouts keep navigation and WebShell usable at 1366 and 1920 widths', () => {
  const css = read('css/v3.css');
  assert.match(css, /@media \(max-width: 1366px\)/);
  assert.match(css, /terminal-container[^}]*calc\(100vh/);
  assert.match(css, /overflow-x:\s*auto/);
});

test('monitoring is grouped into realtime, history and alert views', () => {
  const html = read('index.html');
  for (const view of ['realtime', 'history', 'alerts']) assert.match(html, new RegExp(`data-monitor-view="${view}"`));
  assert.match(read('js/monitor.js'), /function activateMonitorWorkspace/);
  assert.match(read('js/monitor.js'), /stopMonitorPolling\(\)/);
  assert.match(read('js/monitor.js'), /MonitorState\.view !== 'realtime'/);
});

test('technical errors are mapped to friendly user messages', () => {
  const toast = read('js/toast.js');
  assert.match(toast, /function friendlyUiMessage/);
  assert.match(toast, /ECONNREFUSED/);
  assert.match(toast, /Invalid IP address/);
  assert.match(toast, /技术详情/);
});
