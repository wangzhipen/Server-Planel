/** File-manager filtering and selection-state regression tests. */
const fs = require('fs');
const path = require('path');
const vm = require('vm');
const test = require('node:test');
const assert = require('node:assert/strict');

function loadFileManager() {
  const context = { AppState: { fileListDir: '' }, getFileExt: name => String(name).split('.').pop().toLowerCase(), sanitizeDirPath: value => String(value || '').replace(/^\/+|\/+$/g, '') };
  const source = fs.readFileSync(path.join(__dirname, '..', '..', 'js', 'file-manager.js'), 'utf8');
  vm.runInNewContext(`${source}\nglobalThis.__test = { FileManagerState, fileManagerVisibleFiles, getFileKind, syncFileManagerDirectory, filePathForDir };`, context);
  return context.__test;
}

test('file manager keeps directories first while filtering and sorting current files', () => {
  const client = loadFileManager();
  const files = [
    { name: 'z.log', size: 10, modified: '2026-08-01T00:00:00.000Z', isDir: false },
    { name: 'assets', size: 0, modified: '2026-08-02T00:00:00.000Z', isDir: true },
    { name: 'a.txt', size: 20, modified: '2026-08-03T00:00:00.000Z', isDir: false },
  ];
  client.FileManagerState.search = '';
  client.FileManagerState.sort = 'name-asc';
  assert.deepEqual(client.fileManagerVisibleFiles(files).map(file => file.name), ['assets', 'a.txt', 'z.log']);
  client.FileManagerState.search = 'log';
  assert.deepEqual(client.fileManagerVisibleFiles(files).map(file => file.name), ['z.log']);
  assert.equal(client.getFileKind({ name: 'assets', isDir: true }), '目录');
});

test('file manager clears selections when the directory changes', () => {
  const client = loadFileManager();
  client.syncFileManagerDirectory('logs');
  client.FileManagerState.selected.add('app.log');
  client.syncFileManagerDirectory('archives');
  assert.equal(client.FileManagerState.selected.size, 0);
});

test('file manager keeps action paths bound to the source directory', () => {
  const client = loadFileManager();
  assert.equal(client.filePathForDir('release/v1', { name: 'app.tar.gz' }), 'release/v1/app.tar.gz');
  assert.equal(client.filePathForDir('', { name: 'app.tar.gz' }), 'app.tar.gz');
});
