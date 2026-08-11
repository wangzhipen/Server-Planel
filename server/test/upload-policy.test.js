const test = require('node:test');
const assert = require('node:assert/strict');
const { safeUploadFileName, validateUploadContentType } = require('../upload-policy');

test('upload policy keeps arbitrary binary files while removing path traversal', () => {
  assert.equal(safeUploadFileName('../../release package.tar.gz'), 'release_package.tar.gz');
  assert.equal(safeUploadFileName('业务包.zip'), '业务包.zip');
  assert.throws(() => safeUploadFileName(`bad\0name.zip`), /文件名无效/);
});

test('upload policy rejects header injection without imposing an extension allowlist', () => {
  assert.equal(validateUploadContentType('application/octet-stream'), 'application/octet-stream');
  assert.throws(() => validateUploadContentType('text/plain\r\nX-Test: bad'), /内容类型无效/);
});
