const test = require('node:test');
const assert = require('node:assert/strict');
const { normalizeRemoteDirectory, safeRemoteFileName } = require('../remote-upload');

test('remote upload validates absolute directories and rejects special paths', () => {
  assert.equal(normalizeRemoteDirectory('/var/www/releases'), '/var/www/releases');
  assert.throws(() => normalizeRemoteDirectory('var/www'), /绝对路径/);
  assert.throws(() => normalizeRemoteDirectory('/proc/uploads'), /特殊目录/);
  assert.throws(() => normalizeRemoteDirectory('/var/../etc'), /路径无效/);
});

test('remote upload sanitizes file names without allowing traversal', () => {
  assert.equal(safeRemoteFileName('../release app.tar.gz'), 'release_app.tar.gz');
  assert.equal(safeRemoteFileName(''), 'file');
});
