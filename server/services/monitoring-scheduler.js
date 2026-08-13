'use strict';

/** Bounded server-side scheduler for durable Host monitoring collection. */
const DAY_MS = 24 * 60 * 60 * 1000;

function inRange(value, fallback, minimum, maximum) {
  const number = Number(value);
  return Number.isInteger(number) && number >= minimum && number <= maximum ? number : fallback;
}

class MonitoringScheduler {
  constructor({ hosts, resolveHostConnection, collector, monitoring, settings, alertEvaluator = null, alerting = null, softwareTasks = null, setInterval: createInterval = setInterval, clearInterval: clear = clearInterval, now = Date.now }) {
    this.hosts = hosts; this.resolveHostConnection = resolveHostConnection; this.collector = collector; this.monitoring = monitoring; this.settings = settings;
    this.alertEvaluator = alertEvaluator; this.alerting = alerting; this.softwareTasks = softwareTasks; this.createInterval = createInterval; this.clearInterval = clear; this.now = now; this.timer = null; this.failedHosts = new Set(); this.lastCleanupAt = 0; this.activeRun = null;
  }
  isRunning() { return this.timer !== null; }
  async readSettings() {
    const read = async (key, fallback, min, max) => {
      const row = await this.settings.get(key);
      return inRange(row?.value, fallback, min, max);
    };
    return { sampleIntervalSeconds: await read('monitor.sampleIntervalSeconds', 60, 30, 3600), retentionDays: await read('monitor.retentionDays', 7, 1, 90), maxConcurrency: await read('monitor.maxConcurrency', 5, 1, 20), alertRetentionDays: await read('alert.historyRetentionDays', 90, 1, 365), notificationRetentionDays: await read('alert.notificationRetentionDays', 30, 1, 365), softwareTaskRetentionDays: await read('software.taskRetentionDays', 90, 1, 365), softwareTaskLogRetentionDays: await read('software.taskLogRetentionDays', 30, 1, 365) };
  }
  async start() {
    if (this.isRunning()) return false;
    const { sampleIntervalSeconds } = await this.readSettings();
    this.timer = this.createInterval(() => { this.runOnce().catch(error => console.error('[MONITOR_SCHEDULER_FAILED]', JSON.stringify({ code: error?.code || 'MONITOR_SCHEDULER_FAILED' }))); }, sampleIntervalSeconds * 1000);
    if (typeof this.timer?.unref === 'function') this.timer.unref();
    return true;
  }
  stop() { if (!this.isRunning()) return false; this.clearInterval(this.timer); this.timer = null; return true; }
  async waitForIdle() { if (this.activeRun) await this.activeRun; }
  async restart() { this.stop(); return this.start(); }
  async collectHost(host) {
    try {
      const connection = await this.resolveHostConnection(host.id, 'monitor');
      const sample = await this.collector.collect(connection, host);
      await this.monitoring.insertSample(host.id, sample);
      try { await this.alertEvaluator?.evaluateHostSample(host, sample, sample.disks || []); } catch (error) { console.error('[ALERT_EVALUATION_FAILED]', JSON.stringify({ code: error?.code || 'ALERT_EVALUATION_FAILED', hostId: host.id })); }
      if (this.failedHosts.delete(host.id)) await this.monitoring.recordEvent(host.id, { eventType: 'collection_recovered', severity: 'info', message: '监控采集已恢复' });
      try { await this.alertEvaluator?.evaluateCollectionRecovered(host); } catch (error) { console.error('[ALERT_EVALUATION_FAILED]', JSON.stringify({ code: error?.code || 'ALERT_EVALUATION_FAILED', hostId: host.id })); }
    } catch (error) {
      if (!this.failedHosts.has(host.id)) {
        this.failedHosts.add(host.id);
        await this.monitoring.recordEvent(host.id, { eventType: 'collection_failed', severity: 'error', message: '监控采集失败' });
        try { await this.alertEvaluator?.evaluateCollectionFailure(host); } catch (evaluationError) { console.error('[ALERT_EVALUATION_FAILED]', JSON.stringify({ code: evaluationError?.code || 'ALERT_EVALUATION_FAILED', hostId: host.id })); }
      }
    }
  }
  async runBounded(hosts, concurrency) {
    let index = 0;
    const worker = async () => {
      while (index < hosts.length) { const host = hosts[index]; index += 1; await this.collectHost(host); }
    };
    await Promise.all(Array.from({ length: Math.min(concurrency, hosts.length) }, worker));
  }
  async runOnce() {
    if (this.activeRun) return false;
    const run = this.runCollectionCycle();
    this.activeRun = run;
    try { await run; return true; }
    finally { if (this.activeRun === run) this.activeRun = null; }
  }
  async runCollectionCycle() {
    const config = await this.readSettings();
    const allHosts = await this.hosts.list();
    const hosts = allHosts.filter(host => host.enabled && host.monitorType !== 'none' && host.connectionMode !== 'agent');
    await this.runBounded(hosts, config.maxConcurrency);
    const now = this.now();
    if (now - this.lastCleanupAt >= DAY_MS) {
      await this.monitoring.removeOlderThan(new Date(now - config.retentionDays * DAY_MS).toISOString());
      await this.alerting?.removeOlderThan({ alertsBefore: new Date(now - config.alertRetentionDays * DAY_MS).toISOString(), deliveriesBefore: new Date(now - config.notificationRetentionDays * DAY_MS).toISOString() });
      await this.softwareTasks?.removeOlderThan({ tasksBefore: new Date(now - config.softwareTaskRetentionDays * DAY_MS).toISOString(), logsBefore: new Date(now - config.softwareTaskLogRetentionDays * DAY_MS).toISOString() });
      this.lastCleanupAt = now;
    }
  }
}

module.exports = { MonitoringScheduler };
