'use strict';

const fs = require('fs');
const path = require('path');
const test = require('node:test');
const assert = require('node:assert/strict');

const root = path.join(__dirname, '..', '..');
const index = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
const icons = fs.readFileSync(path.join(root, 'js', 'icons.js'), 'utf8');

test('3.0 serves terminal assets locally and loads the semantic icon layer first', () => {
  assert.match(index, /\/vendor\/xterm\/css\/xterm\.css/);
  assert.match(index, /\/vendor\/xterm\/lib\/xterm\.js/);
  assert.doesNotMatch(index, /cdn\.jsdelivr\.net/);
  assert.ok(index.indexOf('js/icons.js') < index.indexOf('js/config.js'));
  assert.match(icons, /function uiIcon\(name/);
});

test('WebShell and file workspace actions have explicit accessible labels', () => {
  for (const label of ['新建会话', '断开', '清屏', '复制', '重连', '全屏']) {
    assert.match(index, new RegExp(`>${label}<`));
  }
  assert.match(index, /文件工作区/);
  assert.match(index, /分片缓存和远程上传临时目录由系统自动管理/);
  assert.match(index, /生产就绪检查/);
});
