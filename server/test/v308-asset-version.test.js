'use strict';

/** V3.0.8 single-source application and static asset version contracts. */
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', '..');
const version = require('../package.json').version;

test('package version is the only release value used by health and Agent metadata', () => {
  const server = fs.readFileSync(path.join(root, 'server', 'server.js'), 'utf8');
  const installer = require('../agent-installer').buildAgentInstallScript();
  assert.equal(version, '3.0.8');
  assert.match(server, /const \{ version: PANEL_VERSION \} = require\('\.\/package\.json'\)/);
  assert.equal(installer.includes(`'version': '${version}'`), true);
});

test('application shell injects one asset version into core CSS and JavaScript', () => {
  const html = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
  const server = fs.readFileSync(path.join(root, 'server', 'server.js'), 'utf8');
  const references = [...html.matchAll(/(?:href|src)="([^"]+\?v=__ASSET_VERSION__)"/g)].map(match => match[1]);
  assert.deepEqual(references, ['css/styles.css?v=__ASSET_VERSION__', 'css/v3.css?v=__ASSET_VERSION__', 'js/ai-assistant-v2.js?v=__ASSET_VERSION__', 'js/app.js?v=__ASSET_VERSION__']);
  assert.match(html, /<meta name="panel-app-version" content="__ASSET_VERSION__" \/>/);
  assert.match(fs.readFileSync(path.join(root, 'js', 'config.js'), 'utf8'), /meta\[name="panel-app-version"\]/);
  assert.match(server, /template\.replaceAll\('__ASSET_VERSION__', ASSET_VERSION\)/);
});
