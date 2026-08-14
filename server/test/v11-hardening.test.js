/** V1.1 安全与稳定性回归：请求重试、监控凭据和资源清理边界。 */
'use strict';

const assert = require('node:assert/strict');
const { test } = require('node:test');
const fs = require('node:fs');
const path = require('node:path');
const root = path.join(__dirname, '..', '..');

test('HTTP retries are restricted to safe methods by default', () => {
  const source = fs.readFileSync(path.join(root, 'js', 'http.js'), 'utf8');
  assert.match(source, /\['GET', 'HEAD', 'OPTIONS'\]\.includes\(method\)/);
  assert.match(source, /options\.retrySafe === true/);
});

test('monitor API consumes a connection ticket instead of request credentials', () => {
  const source = fs.readFileSync(path.join(root, 'server', 'server.js'), 'utf8');
  assert.match(source, /connectionTicket/);
  assert.doesNotMatch(source, /const \{ host, port, username, password, privateKey, platform, monitorBackend/);
});

test('chunk merge retains temporary files until an operator authorizes cleanup', () => {
  const source = fs.readFileSync(path.join(root, 'server', 'routes', 'upload.js'), 'utf8');
  assert.match(source, /CHUNK_UPLOAD_RETAINED/);
  assert.match(source, /REMOTE_UPLOAD_RETAINED/);
  assert.doesNotMatch(source, /fs\.(promises\.)?rm\(/);
  assert.doesNotMatch(source, /fs\.(promises\.)?unlink\(/);
});

test('V1.1B loads only the V2 AI assistant and routes file payloads through HTTP helpers', () => {
  const index = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
  const files = fs.readFileSync(path.join(root, 'js', 'file-manager.js'), 'utf8');
  const preview = fs.readFileSync(path.join(root, 'js', 'preview.js'), 'utf8');
  assert.doesNotMatch(index, /<script src="js\/ai-assistant\.js"><\/script>/);
  assert.match(index, /<script src="js\/ai-assistant-v2\.js(?:\?v=__ASSET_VERSION__)?"><\/script>/);
  assert.match(files, /http\.blob\(/);
  assert.match(preview, /http\.(blob|text)\(/);
});
