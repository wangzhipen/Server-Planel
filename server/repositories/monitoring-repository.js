'use strict';

/** SQLite repository for normalized historical monitoring samples and events. */
const { normalizeMonitoringSample } = require('../services/monitoring-sample');
const MAX_DISKS_PER_SAMPLE = 64;

function finite(value, { min = -Infinity, max = Infinity, nullable = true, integer = false } = {}) {
  if (value === null || value === undefined || value === '') {
    if (nullable) return null;
    throw new Error('Monitoring sample is invalid');
  }
  const number = Number(value);
  if (!Number.isFinite(number) || number < min || number > max || (integer && !Number.isInteger(number))) throw new Error('Monitoring sample is invalid');
  return number;
}

function validTimestamp(value) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) throw new Error('Monitoring sample is invalid');
  return date.toISOString();
}

function round(value) { return value === null || value === undefined ? null : Number(Number(value).toFixed(2)); }
function normalizeDisk(disk = {}) {
  const mountPoint = String(disk.mountPoint || '').trim();
  if (!mountPoint || mountPoint.length > 512) throw new Error('Monitoring sample is invalid');
  const totalBytes = finite(disk.totalBytes, { min: 0, integer: true });
  const usedBytes = finite(disk.usedBytes, { min: 0, integer: true });
  const freeBytes = finite(disk.freeBytes, { min: 0, integer: true });
  const usagePercent = finite(disk.usagePercent, { min: 0, max: 100 });
  if (totalBytes !== null && usedBytes !== null && usedBytes > totalBytes) throw new Error('Monitoring sample is invalid');
  return { mountPoint, filesystem: String(disk.filesystem || '').slice(0, 512) || null, totalBytes, usedBytes, freeBytes, usagePercent };
}

function normalizeSample(input = {}) {
  const disks = input.disks === undefined ? [] : input.disks;
  if (!Array.isArray(disks) || disks.length > MAX_DISKS_PER_SAMPLE) throw new Error('Monitoring sample is invalid');
  const memoryUsedBytes = finite(input.memoryUsedBytes, { min: 0, integer: true });
  const memoryTotalBytes = finite(input.memoryTotalBytes, { min: 0, integer: true });
  if (memoryUsedBytes !== null && memoryTotalBytes !== null && memoryUsedBytes > memoryTotalBytes) throw new Error('Monitoring sample is invalid');
  const collectorType = String(input.collectorType || '').trim().toLowerCase();
  if (!['ssh', 'prometheus', 'prometheus-windows', 'ssh-windows', 'agent'].includes(collectorType)) throw new Error('Monitoring sample is invalid');
  return {
    collectedAt: validTimestamp(input.collectedAt), collectorType,
    cpuPercent: finite(input.cpuPercent, { min: 0, max: 100 }),
    memoryUsedBytes, memoryTotalBytes,
    memoryPercent: finite(input.memoryPercent, { min: 0, max: 100 }),
    load1: finite(input.load1, { min: 0 }), load5: finite(input.load5, { min: 0 }), load15: finite(input.load15, { min: 0 }),
    networkRxBytesPerSec: finite(input.networkRxBytesPerSec, { min: 0 }), networkTxBytesPerSec: finite(input.networkTxBytesPerSec, { min: 0 }),
    processCount: finite(input.processCount, { min: 0, integer: true }), uptimeSeconds: finite(input.uptimeSeconds, { min: 0, integer: true }),
    disks: disks.map(normalizeDisk),
  };
}

function mappedSample(row) {
  if (!row) return null;
  return normalizeMonitoringSample({
    collectedAt: row.collected_at, cpuPercent: row.cpu_percent, memoryUsedBytes: row.memory_used_bytes, memoryTotalBytes: row.memory_total_bytes, memoryPercent: row.memory_percent,
    load1: row.load_1, load5: row.load_5, load15: row.load_15, networkRxBytesPerSec: row.network_rx_bytes_per_sec, networkTxBytesPerSec: row.network_tx_bytes_per_sec,
    processCount: row.process_count, uptimeSeconds: row.uptime_seconds, collectorType: row.collector_type,
  }, { hostId: row.host_id, source: row.collector_type });
}

function createMonitoringRepository(database) {
  async function insertSample(hostId, input) {
    const host = String(hostId || ''); const sample = normalizeSample(input); const createdAt = new Date().toISOString();
    await database.transaction(async tx => {
      const existing = await tx.get('SELECT id FROM hosts WHERE id = ?', [host]);
      if (!existing) throw new Error('Host does not exist');
      await tx.run(`INSERT INTO monitor_samples (host_id, collected_at, cpu_percent, memory_used_bytes, memory_total_bytes, memory_percent, load_1, load_5, load_15, network_rx_bytes_per_sec, network_tx_bytes_per_sec, process_count, uptime_seconds, collector_type, created_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, [host, sample.collectedAt, sample.cpuPercent, sample.memoryUsedBytes, sample.memoryTotalBytes, sample.memoryPercent, sample.load1, sample.load5, sample.load15, sample.networkRxBytesPerSec, sample.networkTxBytesPerSec, sample.processCount, sample.uptimeSeconds, sample.collectorType, createdAt]);
      for (const disk of sample.disks) await tx.run(`INSERT INTO monitor_disk_samples (host_id, collected_at, mount_point, filesystem, total_bytes, used_bytes, free_bytes, usage_percent, created_at)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, [host, sample.collectedAt, disk.mountPoint, disk.filesystem, disk.totalBytes, disk.usedBytes, disk.freeBytes, disk.usagePercent, createdAt]);
    });
    return sample;
  }
  async function latest(hostId) { return mappedSample(await database.get('SELECT * FROM monitor_samples WHERE host_id = ? ORDER BY collected_at DESC, id DESC LIMIT 1', [String(hostId)])); }
  async function latestDisks(hostId) {
    const row = await database.get('SELECT collected_at FROM monitor_disk_samples WHERE host_id = ? ORDER BY collected_at DESC, id DESC LIMIT 1', [String(hostId)]);
    if (!row) return [];
    return (await database.all('SELECT mount_point, filesystem, total_bytes, used_bytes, free_bytes, usage_percent, collected_at FROM monitor_disk_samples WHERE host_id = ? AND collected_at = ? ORDER BY usage_percent DESC, mount_point COLLATE NOCASE', [String(hostId), row.collected_at])).map(item => ({ mountPoint: item.mount_point, filesystem: item.filesystem, totalBytes: item.total_bytes, usedBytes: item.used_bytes, freeBytes: item.free_bytes, usagePercent: item.usage_percent, collectedAt: item.collected_at }));
  }
  async function history(hostId, { from, to, bucketSeconds }) {
    const start = validTimestamp(from); const end = validTimestamp(to); const bucket = Number(bucketSeconds);
    if (!Number.isInteger(bucket) || bucket < 1 || bucket > 86400 || start >= end) throw new Error('Monitoring history query is invalid');
    const rows = await database.all(`SELECT bucket, MIN(cpu_percent) AS cpu_min, AVG(cpu_percent) AS cpu_avg, MAX(cpu_percent) AS cpu_max, MIN(memory_percent) AS memory_min, AVG(memory_percent) AS memory_avg, MAX(memory_percent) AS memory_max, MIN(network_rx_bytes_per_sec) AS rx_min, AVG(network_rx_bytes_per_sec) AS rx_avg, MAX(network_rx_bytes_per_sec) AS rx_max, MIN(network_tx_bytes_per_sec) AS tx_min, AVG(network_tx_bytes_per_sec) AS tx_avg, MAX(network_tx_bytes_per_sec) AS tx_max
      FROM (SELECT ((CAST(strftime('%s', collected_at) AS INTEGER) / ?) * ?) AS bucket, * FROM monitor_samples WHERE host_id = ? AND collected_at >= ? AND collected_at <= ?) GROUP BY bucket ORDER BY bucket ASC LIMIT 500`, [bucket, bucket, String(hostId), start, end]);
    const metrics = (row, prefix) => ({ min: round(row[`${prefix}_min`]), avg: round(row[`${prefix}_avg`]), max: round(row[`${prefix}_max`]) });
    return rows.map(row => ({ timestamp: new Date(row.bucket * 1000).toISOString(), cpu: metrics(row, 'cpu'), memory: metrics(row, 'memory'), networkRx: metrics(row, 'rx'), networkTx: metrics(row, 'tx') }));
  }
  async function summary(hostId, { from, to }) {
    const start = validTimestamp(from); const end = validTimestamp(to); if (start >= end) throw new Error('Monitoring history query is invalid');
    const stats = await database.get(`SELECT MIN(cpu_percent) AS cpu_min, AVG(cpu_percent) AS cpu_avg, MAX(cpu_percent) AS cpu_max, MIN(memory_percent) AS memory_min, AVG(memory_percent) AS memory_avg, MAX(memory_percent) AS memory_max, MIN(network_rx_bytes_per_sec) AS rx_min, AVG(network_rx_bytes_per_sec) AS rx_avg, MAX(network_rx_bytes_per_sec) AS rx_max, MIN(network_tx_bytes_per_sec) AS tx_min, AVG(network_tx_bytes_per_sec) AS tx_avg, MAX(network_tx_bytes_per_sec) AS tx_max FROM monitor_samples WHERE host_id = ? AND collected_at >= ? AND collected_at <= ?`, [String(hostId), start, end]);
    const current = await database.get('SELECT cpu_percent, memory_percent, network_rx_bytes_per_sec, network_tx_bytes_per_sec FROM monitor_samples WHERE host_id = ? AND collected_at >= ? AND collected_at <= ? ORDER BY collected_at DESC, id DESC LIMIT 1', [String(hostId), start, end]);
    const metric = (prefix, field) => ({ min: round(stats[`${prefix}_min`]), avg: round(stats[`${prefix}_avg`]), max: round(stats[`${prefix}_max`]), current: round(current?.[field]) });
    return { cpu: metric('cpu', 'cpu_percent'), memory: metric('memory', 'memory_percent'), networkRx: metric('rx', 'network_rx_bytes_per_sec'), networkTx: metric('tx', 'network_tx_bytes_per_sec') };
  }
  async function recordEvent(hostId, { eventType, severity = 'error', message, details = null, occurredAt = new Date().toISOString() }) {
    const type = String(eventType || ''); const level = String(severity || ''); const text = String(message || '').slice(0, 512);
    if (!['collection_failed', 'collection_recovered'].includes(type) || !['info', 'warning', 'error'].includes(level) || !text) throw new Error('Monitoring event is invalid');
    const detailValue = details === null ? null : JSON.stringify(details).slice(0, 4096);
    await database.run('INSERT INTO monitor_events (host_id, event_type, severity, message, occurred_at, details, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)', [String(hostId), type, level, text, validTimestamp(occurredAt), detailValue, new Date().toISOString()]);
  }
  async function recentEvents(hostId, limit = 20) { const count = Math.max(1, Math.min(50, Number(limit) || 20)); return (await database.all('SELECT event_type, severity, message, occurred_at FROM monitor_events WHERE host_id = ? ORDER BY occurred_at DESC, id DESC LIMIT ?', [String(hostId), count])).map(row => ({ eventType: row.event_type, severity: row.severity, message: row.message, occurredAt: row.occurred_at })); }
  async function removeOlderThan(cutoff) {
    const date = validTimestamp(cutoff);
    return database.transaction(async tx => {
      const disks = await tx.run('DELETE FROM monitor_disk_samples WHERE collected_at < ?', [date]);
      const samples = await tx.run('DELETE FROM monitor_samples WHERE collected_at < ?', [date]);
      const events = await tx.run('DELETE FROM monitor_events WHERE occurred_at < ?', [date]);
      return { samples: samples.changes, disks: disks.changes, events: events.changes };
    });
  }
  return { insertSample, latest, latestDisks, history, summary, recordEvent, recentEvents, removeOlderThan, normalizeSample };
}

module.exports = { createMonitoringRepository, normalizeSample };
