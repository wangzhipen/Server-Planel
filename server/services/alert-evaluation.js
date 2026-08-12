'use strict';

/** Evaluates normalized live monitoring samples against durable Host alert rules. */
function compare(value, operator, threshold) {
  if (!Number.isFinite(value)) return false;
  if (operator === '>') return value > threshold;
  if (operator === '>=') return value >= threshold;
  if (operator === '<') return value < threshold;
  if (operator === '<=') return value <= threshold;
  if (operator === '==') return value === threshold;
  return false;
}
function metricValues(rule, sample = {}, disks = []) {
  if (rule.metric === 'disk_percent') return (disks || []).map(disk => ({ identity: String(disk.mountPoint || ''), value: Number(disk.usagePercent) })).filter(item => item.identity && Number.isFinite(item.value));
  const map = { cpu_percent: sample.cpuPercent, memory_percent: sample.memoryPercent, load_1: sample.load1, collection_failed: sample.collectionFailed ? 1 : 0 };
  const value = Number(map[rule.metric]); return Number.isFinite(value) ? [{ identity: '', value }] : [];
}
function durationReached(start, now, durationSeconds) { return new Date(now).getTime() - new Date(start).getTime() >= Number(durationSeconds || 0) * 1000; }

class AlertEvaluationService {
  constructor({ alerts, channels, now = () => new Date().toISOString(), onFiring = async () => {}, onResolved = async () => {} }) {
    this.alerts = alerts; this.channels = channels; this.now = now; this.onFiring = onFiring; this.onResolved = onResolved;
  }
  async notify(instance, eventType) {
    const rule = await this.alerts.getRule(instance.ruleId); if (!rule?.channelId) return;
    const channel = await this.channels.getChannel(rule.channelId); if (!channel?.enabled) return;
    const payload = { event: `alert.${eventType}`, alert: { id: instance.id, ruleId: instance.ruleId, ruleName: instance.ruleName, severity: instance.severity, hostId: instance.hostId, hostName: instance.hostName, hostAddress: instance.hostAddress, metric: instance.metric, mountPoint: instance.mountPoint || undefined, currentValue: instance.currentValue, threshold: instance.threshold, operator: instance.operator, firedAt: instance.firedAt, resolvedAt: instance.resolvedAt } };
    await this.alerts.enqueueDelivery({ channel, instance, eventType, payload });
  }
  async evaluateValue(rule, host, identity, value, at) {
    const violated = compare(value, rule.operator, rule.threshold); const active = await this.alerts.findActive(rule.id, host.id, identity);
    if (violated) {
      if (!active) {
        const last = await this.alerts.lastResolved(rule.id, host.id, identity);
        if (last?.resolvedAt && rule.cooldownSeconds > 0 && !durationReached(last.resolvedAt, at, rule.cooldownSeconds)) return;
        const pending = await this.alerts.createInstance({ rule, host, mountPoint: identity, value, at });
        if (rule.durationSeconds === 0) { const firing = await this.alerts.fireInstance(pending.id, at); await this.notify(firing, 'firing'); }
        return;
      }
      const observed = await this.alerts.updateObserved(active.id, { value, at, normalObservedAt: null });
      if (observed.state === 'pending' && durationReached(observed.firstObservedAt, at, rule.durationSeconds)) { const firing = await this.alerts.fireInstance(observed.id, at); await this.notify(firing, 'firing'); }
      return;
    }
    if (!active) return;
    if (active.state === 'pending') { await this.alerts.resolveInstance(active.id, 'condition_cleared', false); return; }
    const normalAt = active.normalObservedAt || at; const observed = await this.alerts.updateObserved(active.id, { value, at, normalObservedAt: normalAt });
    if (durationReached(normalAt, at, rule.recoveryDurationSeconds)) { const resolved = await this.alerts.resolveInstance(observed.id, 'condition_cleared', true); if (resolved) await this.notify(resolved, 'resolved'); }
  }
  async evaluateHostSample(host, sample, disks = []) {
    const at = sample.collectedAt || this.now(); const rules = await this.alerts.listEnabledRules(host.id);
    for (const rule of rules) {
      const values = metricValues(rule, sample, disks);
      if (rule.metric === 'disk_percent') {
        for (const item of values) await this.evaluateValue(rule, host, item.identity, item.value, at);
      } else if (values.length) await this.evaluateValue(rule, host, values[0].identity, values[0].value, at);
    }
  }
  async evaluateCollectionFailure(host) {
    return this.evaluateHostSample(host, { collectedAt: this.now(), collectionFailed: true }, []);
  }
  async evaluateCollectionRecovered(host) {
    return this.evaluateHostSample(host, { collectedAt: this.now(), collectionFailed: false }, []);
  }
}

module.exports = { AlertEvaluationService, compare, metricValues };
