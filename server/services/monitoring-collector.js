'use strict';

/** Normalizes SSH and Prometheus monitor data into the V1.4 persistence contract. */
const { runSshCommand } = require('../software/ssh');
const { monitorCommandForPlatform, parseMonitorOutput } = require('../monitor-stats');
const { readPrometheusConfig, collectPrometheusStats } = require('../prometheus-monitor');
const { normalizeMonitoringSample } = require('./monitoring-sample');

function numberOrNull(value) {
  if (value === null || value === undefined || value === '') return null;
  const number = Number(value);
  return Number.isFinite(number) ? number : null;
}
function processCount(value) { const number = Number(value); return Number.isFinite(number) && number >= 0 ? Math.floor(number) : null; }

class MonitoringCollector {
  constructor({ sshCommand = runSshCommand, prometheusConfig = readPrometheusConfig, prometheusCollect = collectPrometheusStats, now = () => new Date().toISOString() } = {}) {
    this.sshCommand = sshCommand; this.prometheusConfig = prometheusConfig; this.prometheusCollect = prometheusCollect; this.now = now; this.counters = new Map();
  }
  withNetworkRates(hostId, raw) {
    const currentAt = Date.parse(raw.sampledAt || this.now()); const previous = this.counters.get(hostId);
    const rate = (current, before) => {
      if (!previous || !Number.isFinite(current) || !Number.isFinite(before) || !Number.isFinite(currentAt) || current < before) return null;
      const seconds = (currentAt - previous.time) / 1000;
      return seconds > 0 ? Math.max(0, (current - before) / seconds) : null;
    };
    const rx = numberOrNull(raw.networkRxBytes); const tx = numberOrNull(raw.networkTxBytes);
    this.counters.set(hostId, { time: currentAt, rx, tx });
    return { networkRxBytesPerSec: numberOrNull(raw.networkRxRate) ?? rate(rx, previous?.rx), networkTxBytesPerSec: numberOrNull(raw.networkTxRate) ?? rate(tx, previous?.tx) };
  }
  normalize(raw, connection, collectorType) {
    const mbToBytes = value => numberOrNull(value) === null ? null : Math.round(numberOrNull(value) * 1024 * 1024);
    const rates = this.withNetworkRates(connection.hostId, raw);
    return normalizeMonitoringSample({ ...raw, sampledAt: raw.sampledAt || this.now(), memoryUsedBytes: numberOrNull(raw.memoryUsedBytes) ?? mbToBytes(raw.memoryUsedMb), memoryTotalBytes: numberOrNull(raw.memoryTotalBytes) ?? mbToBytes(raw.memoryTotalMb), processCount: processCount(raw.processes), uptimeSeconds: processCount(raw.uptimeSeconds), networkRxBytesPerSec: rates.networkRxBytesPerSec, networkTxBytesPerSec: rates.networkTxBytesPerSec }, { hostId: connection.hostId, source: collectorType, now: this.now });
  }
  async collect(connection, host = {}) {
    const config = this.prometheusConfig(); const usePrometheus = host.monitorType !== 'ssh' && config.enabled;
    if (usePrometheus) {
      try { return this.normalize(await this.prometheusCollect(connection.host, config, undefined, connection.platform), connection, connection.platform === 'windows' ? 'prometheus-windows' : 'prometheus'); }
      catch (error) { if (host.monitorType === 'prometheus' || !config.fallbackToSsh) throw error; }
    }
    const result = await this.sshCommand(connection, monitorCommandForPlatform(connection.platform), { timeoutMs: 15000, maxCaptureBytes: 512 * 1024 });
    if (result.code !== 0 && !result.stdout) throw new Error('Monitoring command failed');
    return this.normalize({ sampledAt: this.now(), ...parseMonitorOutput(result.stdout) }, connection, connection.platform === 'windows' ? 'ssh-windows' : 'ssh');
  }
  async processes(connection, { sort = 'cpu', limit = 10 } = {}) {
    const safeLimit = Math.max(1, Math.min(500, Number(limit) || 10)); const key = sort === 'memory' ? 'memory' : 'cpu';
    const command = connection.platform === 'windows'
      ? `$p=Get-Process | Sort-Object ${key === 'cpu' ? 'CPU' : 'WorkingSet64'} -Descending | Select-Object -First ${safeLimit} Id,ProcessName,CPU,WorkingSet64; $p | ConvertTo-Json -Compress`
      : `ps -eo pid=,user=,comm=,%cpu=,%mem=,rss= --sort=-${key === 'cpu' ? 'pcpu' : 'pmem'} | head -n ${safeLimit}`;
    const result = await this.sshCommand(connection, command, { timeoutMs: 15000, maxCaptureBytes: 256 * 1024 });
    if (result.code !== 0 && !result.stdout) throw new Error('Process collection failed');
    if (connection.platform === 'windows') {
      let rows; try { rows = JSON.parse(result.stdout || '[]'); } catch { throw new Error('Process collection returned invalid data'); }
      return (Array.isArray(rows) ? rows : [rows]).filter(Boolean).map(row => ({ pid: Number(row.Id), name: String(row.ProcessName || '').slice(0, 160), user: null, cpuPercent: null, cpuSeconds: numberOrNull(row.CPU), memoryPercent: null, memoryBytes: numberOrNull(row.WorkingSet64) }));
    }
    return result.stdout.split(/\r?\n/).map(line => line.trim()).filter(Boolean).map(line => {
      const [pid, user, name, cpuPercent, memoryPercent, memoryKb] = line.split(/\s+/);
      return { pid: Number(pid), user: String(user || '').slice(0, 120), name: String(name || '').slice(0, 160), cpuPercent: numberOrNull(cpuPercent), memoryPercent: numberOrNull(memoryPercent), memoryBytes: numberOrNull(memoryKb) === null ? null : numberOrNull(memoryKb) * 1024 };
    }).filter(row => Number.isInteger(row.pid) && row.pid >= 0);
  }
}

module.exports = { MonitoringCollector };
