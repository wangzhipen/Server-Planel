'use strict';

/** V1.4B alert lifecycle behavior over public evaluation and repository seams. */
const assert = require('node:assert/strict');
const test = require('node:test');
const { AlertEvaluationService, compare } = require('../services/alert-evaluation');

function memoryAlerts(rules) {
  const instances = []; const deliveries = []; const events = []; let index = 0;
  const active = (ruleId, hostId, mountPoint = '') => instances.find(item => item.ruleId === ruleId && item.hostId === hostId && item.mountPoint === mountPoint && ['pending', 'firing'].includes(item.state)) || null;
  return {
    instances, deliveries, events,
    async listEnabledRules() { return rules.filter(rule => rule.enabled); },
    async getRule(id) { return rules.find(rule => rule.id === id) || null; },
    async findActive(ruleId, hostId, mountPoint) { return active(ruleId, hostId, mountPoint); },
    async lastResolved(ruleId, hostId, mountPoint) { return [...instances].reverse().find(item => item.ruleId === ruleId && item.hostId === hostId && item.mountPoint === mountPoint && item.state === 'resolved') || null; },
    async createInstance({ rule, host, mountPoint, value, at }) { const item = { id: `alert-${++index}`, ruleId: rule.id, hostId: host.id, hostName: host.name, hostAddress: host.address, ruleName: rule.name, metric: rule.metric, operator: rule.operator, threshold: rule.threshold, severity: rule.severity, mountPoint, state: 'pending', firstObservedAt: at, lastObservedAt: at, currentValue: value, peakValue: value, normalObservedAt: null }; instances.push(item); events.push(['pending', item.id]); return item; },
    async updateObserved(id, { value, at, normalObservedAt }) { const item = instances.find(row => row.id === id); item.lastObservedAt = at; item.currentValue = value; item.peakValue = Math.max(item.peakValue, value); if (normalObservedAt !== undefined) item.normalObservedAt = normalObservedAt; return item; },
    async fireInstance(id, at) { const item = instances.find(row => row.id === id); item.state = 'firing'; item.firedAt ||= at; item.normalObservedAt = null; events.push(['firing', id]); return item; },
    async resolveInstance(id, reason) { const item = instances.find(row => row.id === id); item.state = 'resolved'; item.resolvedAt = item.lastObservedAt; item.resolvedReason = reason; events.push(['resolved', id, reason]); return item; },
    async enqueueDelivery(input) { deliveries.push(input); },
  };
}
const host = { id: 'host-a', name: 'web-01', address: '192.0.2.10' };
const sample = (at, cpuPercent) => ({ collectedAt: at, cpuPercent });

test('comparison is allowlisted behavior without eval', () => {
  assert.equal(compare(91, '>', 90), true); assert.equal(compare(90, '>=', 90), true); assert.equal(compare(90, 'unknown', 90), false);
});

test('CPU rule persists pending, fires after duration, and resolves after recovery duration', async () => {
  const rule = { id: 'cpu', name: 'CPU high', hostId: host.id, metric: 'cpu_percent', operator: '>', threshold: 90, severity: 'critical', durationSeconds: 300, recoveryDurationSeconds: 120, cooldownSeconds: 0, channelId: 'channel-a', enabled: true };
  const alerts = memoryAlerts([rule]); const evaluator = new AlertEvaluationService({ alerts, channels: { getChannel: async () => ({ id: 'channel-a', name: 'ops', enabled: true }) } });
  await evaluator.evaluateHostSample(host, sample('2026-08-12T00:00:00.000Z', 95)); assert.equal(alerts.instances[0].state, 'pending');
  await evaluator.evaluateHostSample(host, sample('2026-08-12T00:04:00.000Z', 96)); assert.equal(alerts.instances[0].state, 'pending');
  await evaluator.evaluateHostSample(host, sample('2026-08-12T00:05:00.000Z', 94)); assert.equal(alerts.instances[0].state, 'firing'); assert.equal(alerts.deliveries.length, 1);
  await evaluator.evaluateHostSample(host, sample('2026-08-12T00:05:30.000Z', 80)); assert.equal(alerts.instances[0].state, 'firing');
  await evaluator.evaluateHostSample(host, sample('2026-08-12T00:07:30.000Z', 80)); assert.equal(alerts.instances[0].state, 'resolved'); assert.equal(alerts.deliveries.length, 2);
});

test('pending reset and disk mount identity avoid false firing and duplicate instances', async () => {
  const rules = [{ id: 'cpu', name: 'CPU high', hostId: host.id, metric: 'cpu_percent', operator: '>', threshold: 90, severity: 'warning', durationSeconds: 300, recoveryDurationSeconds: 0, cooldownSeconds: 0, enabled: true }, { id: 'disk', name: 'Disk high', hostId: host.id, metric: 'disk_percent', operator: '>', threshold: 90, severity: 'critical', durationSeconds: 0, recoveryDurationSeconds: 0, cooldownSeconds: 0, enabled: true }];
  const alerts = memoryAlerts(rules); const evaluator = new AlertEvaluationService({ alerts, channels: { getChannel: async () => null } });
  await evaluator.evaluateHostSample(host, sample('2026-08-12T00:00:00.000Z', 95)); await evaluator.evaluateHostSample(host, sample('2026-08-12T00:02:00.000Z', 80)); await evaluator.evaluateHostSample(host, sample('2026-08-12T00:06:00.000Z', 95));
  assert.equal(alerts.instances.filter(item => item.ruleId === 'cpu' && item.state === 'firing').length, 0);
  await evaluator.evaluateHostSample(host, { collectedAt: '2026-08-12T00:07:00.000Z' }, [{ mountPoint: '/', usagePercent: 70 }, { mountPoint: '/data', usagePercent: 96 }]);
  assert.equal(alerts.instances.filter(item => item.ruleId === 'disk' && item.state === 'firing').length, 1); assert.equal(alerts.instances.find(item => item.ruleId === 'disk').mountPoint, '/data');
});

test('collection failures use the same lifecycle and do not create repeated firing notifications', async () => {
  const rule = { id: 'failed', name: 'Collector failure', hostId: host.id, metric: 'collection_failed', operator: '==', threshold: 1, severity: 'critical', durationSeconds: 0, recoveryDurationSeconds: 0, cooldownSeconds: 0, channelId: 'channel-a', enabled: true };
  const alerts = memoryAlerts([rule]); const evaluator = new AlertEvaluationService({ alerts, channels: { getChannel: async () => ({ id: 'channel-a', name: 'ops', enabled: true }) }, now: (() => { let index = 0; return () => `2026-08-12T00:00:0${index++}.000Z`; })() });
  await evaluator.evaluateCollectionFailure(host); await evaluator.evaluateCollectionFailure(host); assert.equal(alerts.instances.length, 1); assert.equal(alerts.deliveries.length, 1);
  await evaluator.evaluateCollectionRecovered(host); assert.equal(alerts.instances[0].state, 'resolved'); assert.equal(alerts.deliveries.length, 2);
});
