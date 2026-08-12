'use strict';

/** V1.4B browser contract for the embedded alerting and notification workbench. */
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const test = require('node:test');

const root = path.join(__dirname, '..', '..');
const index = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
const alerts = fs.readFileSync(path.join(root, 'js', 'alerts.js'), 'utf8');
const app = fs.readFileSync(path.join(root, 'js', 'app.js'), 'utf8');
const assetsRoute = fs.readFileSync(path.join(root, 'server', 'routes', 'assets.js'), 'utf8');

test('monitoring page embeds alert lifecycle, rule and webhook workspaces', () => {
  for (const id of ['alertingWorkspace', 'activeAlertList', 'alertHistoryList', 'alertRuleForm', 'alertChannelForm']) assert.match(index, new RegExp(`id="${id}"`));
  assert.match(index, /<script src="js\/alerts\.js"><\/script>/);
  assert.match(app, /initAlerts\(\);/);
});

test('alerting browser client uses the shared HTTP and modal boundaries for safe operations', () => {
  for (const route of ['/api/alerts/rules', '/api/alerts?', '/api/notifications/channels']) assert.match(alerts, new RegExp(route.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')));
  assert.match(alerts, /http\.post\(`\/api\/notifications\/channels\/\$\{encodeURIComponent\(id\)\}\/test`/);
  assert.match(alerts, /showModal\(\{ title: '删除告警规则'/);
  assert.match(alerts, /showModal\(\{ title: '删除 Webhook 渠道'/);
  assert.doesNotMatch(alerts, /\bfetch\s*\(/);
  assert.doesNotMatch(alerts, /confirm\s*\(/);
});

test('alert and delivery retention are configurable through the existing panel settings boundary', () => {
  for (const setting of ['alertHistoryRetentionDays', 'notificationHistoryRetentionDays']) {
    assert.match(app, new RegExp(setting));
    assert.match(assetsRoute, new RegExp(setting));
  }
});
