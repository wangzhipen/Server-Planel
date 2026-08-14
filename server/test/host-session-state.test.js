'use strict';

/** Regression contracts for authenticated host hydration and connection status semantics. */
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const test = require('node:test');

const hostsSource = fs.readFileSync(path.join(__dirname, '../../js/hosts.js'), 'utf8');
const authSource = fs.readFileSync(path.join(__dirname, '../../js/auth.js'), 'utf8');
const connectionSource = fs.readFileSync(path.join(__dirname, '../../js/connection.js'), 'utf8');

test('authenticated host store never falls back to legacy browser hosts', () => {
  assert.match(hostsSource, /AppState\.isAuthenticated \? \[\] : this\.readRaw\(\)/);
  assert.match(hostsSource, /this\.serverHosts = \[\];/);
  assert.match(hostsSource, /refreshError = error/);
});

test('JWT restore and login hydrate authoritative server hosts before rendering', () => {
  assert.match(authSource, /return typeof HostStore !== 'undefined' \? HostStore : globalThis\.HostStore/);
  assert.match(authSource, /await hostStore\.refreshServer\(\)/);
  assert.match(authSource, /await hostStore\?\.refreshServer\?\.\(\)/);
  assert.match(connectionSource, /已登录 · 未连接主机/);
});
