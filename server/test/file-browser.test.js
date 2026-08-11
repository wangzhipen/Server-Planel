'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const { isInternalUploadPath, filterVisibleUploadNames, describeFileEntry } = require('../file-browser');

test('file workspace hides panel internals without hiding normal user folders', () => {
  assert.equal(isInternalUploadPath('.chunks'), true);
  assert.equal(isInternalUploadPath('.remote-upload-temp/item.part'), true);
  assert.equal(isInternalUploadPath('.gitkeep'), true);
  assert.equal(isInternalUploadPath('tmp'), false);
  assert.deepEqual(
    filterVisibleUploadNames(['.chunks', '.remote-upload-temp', '.gitkeep', 'tmp', 'release.zip'], ''),
    ['tmp', 'release.zip'],
  );
});

test('file workspace exposes useful permission and owner metadata', () => {
  const entry = describeFileEntry('release.zip', {
    size: 4096,
    mode: 0o100640,
    uid: 1001,
    gid: 1002,
    mtime: new Date('2026-08-11T08:00:00.000Z'),
    isDirectory: () => false,
    isSymbolicLink: () => false,
  });
  assert.deepEqual(entry, {
    name: 'release.zip',
    size: 4096,
    isDir: false,
    isLink: false,
    modified: '2026-08-11T08:00:00.000Z',
    permissions: '640',
    owner: '1001:1002',
  });
});
