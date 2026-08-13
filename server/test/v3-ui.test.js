'use strict';

const fs = require('fs');
const path = require('path');
const test = require('node:test');
const assert = require('node:assert/strict');

const root = path.join(__dirname, '..', '..');
const index = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
const icons = fs.readFileSync(path.join(root, 'js', 'icons.js'), 'utf8');
const software = fs.readFileSync(path.join(root, 'js', 'software.js'), 'utf8');
const terminal = fs.readFileSync(path.join(root, 'js', 'terminal.js'), 'utf8');
const uploader = fs.readFileSync(path.join(root, 'js', 'uploader.js'), 'utf8');
const monitor = fs.readFileSync(path.join(root, 'js', 'monitor.js'), 'utf8');

test('3.0 serves terminal assets locally and loads the semantic icon layer first', () => {
  assert.match(index, /\/vendor\/xterm\/css\/xterm\.css/);
  assert.match(index, /\/vendor\/xterm\/lib\/xterm\.js/);
  assert.doesNotMatch(index, /cdn\.jsdelivr\.net/);
  assert.ok(index.indexOf('js/icons.js') < index.indexOf('js/config.js'));
  assert.match(icons, /function uiIcon\(name/);
});

test('architecture stacks behave as products with module versions and VMware monitoring fields', () => {
  assert.match(index, /id="softwareBundleModules"/);
  assert.match(index, /id="btnSoftwareBundlePreflight"/);
  assert.match(software, /data-product-kind="\$\{item\.productKind\}"/);
  assert.match(software, /componentVersions: selectedBundleComponentVersions\(\)/);
  assert.match(index, /value="vmware">VMware 虚拟机/);
  assert.match(index, /value="prometheus">Prometheus exporter/);
  assert.match(terminal, /isConnectionTicketFresh\(\)/);
  assert.match(uploader, /isConnectionTicketFresh\(\)/);
  assert.match(monitor, /monitorBackend !== 'prometheus'/);
  assert.match(software, /versions\.value === 'custom'/);
});

test('WebShell and file workspace actions have explicit accessible labels', () => {
  for (const label of ['新建会话', '断开', '清屏', '复制', '日志', '重连', '全屏']) {
    assert.match(index, new RegExp(`>${label}<`));
  }
  assert.match(index, /文件工作区/);
  assert.match(index, /分片缓存和远程上传临时目录由系统自动管理/);
  assert.match(index, /生产就绪检查/);
  assert.match(index, /id="btnSoftwareBundlePlan"[^>]*data-ui-icon|id="btnSoftwareBundlePlan"[^>]*>[\s\S]*data-ui-icon="log"/);
  assert.match(index, /id="btnSoftwareBundleDeploy"[^>]*>[\s\S]*data-ui-icon="bolt"/);
  assert.match(index, /data-mode="server"[\s\S]*data-ui-icon="server"/);
  assert.match(index.replace(/\s+/g, ' '), /Windows 主机在远程桌面启用时验证 RDP/);
});

test('V1.9 Host Operations UI stays Host-ID scoped and uses the shared safe interaction seams', () => {
  const operations = fs.readFileSync(path.join(root, 'js', 'host-operations.js'), 'utf8');
  const modules = fs.readFileSync(path.join(root, 'js', 'core', 'panel-modules.js'), 'utf8');
  assert.match(modules, /\['operations', '主机操作'/);
  assert.match(index, /id="hostOperationsOverview"/);
  assert.match(index, /id="hostOperationsServices"/);
  assert.match(index, /id="hostOperationsProcesses"/);
  assert.match(index, /id="hostOperationsPorts"/);
  assert.match(index, /script src="js\/host-operations\.js"/);
  assert.match(operations, /http\.get\(hostOperationsUrl\('\/operations\/overview'\)\)/);
  assert.match(operations, /showModal\(\{/);
  assert.doesNotMatch(operations, /fetch\(/);
  assert.doesNotMatch(operations, /password|privateKey|connectionTicket/);
});
