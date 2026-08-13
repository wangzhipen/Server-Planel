'use strict';

/** Browser contract for monitoring alerts; notification APIs remain compatibility-only. */
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..');
const index = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
const alerts = fs.readFileSync(path.join(root, 'js', 'alerts.js'), 'utf8');
const app = fs.readFileSync(path.join(root, 'js', 'app.js'), 'utf8');
const assetsRoute = fs.readFileSync(path.join(root, 'server', 'routes', 'assets.js'), 'utf8');

test('monitoring page embeds alert lifecycle and rule workspaces without notification channels', () => {
  for (const id of ['alertingWorkspace', 'activeAlertList', 'alertHistoryList', 'alertRuleForm']) assert.match(index, new RegExp(`id="${id}"`));
  assert.doesNotMatch(index, /alertChannelForm|Webhook 渠道|alertRuleChannel/);
  assert.match(index, /<script src="js\/alerts\.js"><\/script>/);
  assert.match(app, /initAlerts\(\);/);
});

test('alerting browser client uses shared HTTP and modal boundaries without channel UI calls', () => {
  for (const route of ['/api/alerts/rules', '/api/alerts?']) assert.match(alerts, new RegExp(route.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
  assert.match(alerts, /showModal\(\{ title: '删除告警规则'/);
  assert.doesNotMatch(alerts, /\/api\/notifications\/channels|Webhook/);
  assert.doesNotMatch(alerts, /\bfetch\s*\(/);
  assert.doesNotMatch(alerts, /confirm\s*\(/);
});

test('alert and delivery retention are configurable through the existing panel settings boundary', () => {
  for (const setting of ['alertHistoryRetentionDays', 'notificationHistoryRetentionDays']) {
    assert.match(app, new RegExp(setting));
    assert.match(assetsRoute, new RegExp(setting));
  }
});
