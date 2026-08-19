'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');

const root = path.join(__dirname, '..', '..');

test('formal browser runtimes use HTTP-relative APIs and plain WebSocket transport', () => {
  const files = [
    'web/static/js/terminal-runtime.js',
    'web/static/js/terminal-runtime-clean.js',
    'web/static/js/files-runtime.js',
    'web/static/js/production-upload-runtime.js',
    'web/static/js/desktop-runtime.js',
    'web/static/remote-desktop.js',
  ];
  for (const relative of files) {
    const source = fs.readFileSync(path.join(root, relative), 'utf8');
    assert.doesNotMatch(source, /wss:\/\//i, relative);
    assert.doesNotMatch(source, /location\.protocol\s*===\s*['"]https:/i, relative);
    assert.match(source, /['"]ws:/, relative);
  }
});

test('legacy browser helper does not make HTTPS a prerequisite for local encryption', () => {
  const source = fs.readFileSync(path.join(root, 'js', 'crypto.js'), 'utf8');
  assert.doesNotMatch(source, /isSecureContext|HTTPS\s+安全连接|https\s+地址访问/i);
  assert.match(source, /window\.crypto\?\.subtle/);
});
