'use strict';

const http = require('http');
const https = require('https');

function readPrometheusConfig(env = process.env) {
  const raw = String(env.PROMETHEUS_URL || '').trim();
  if (!raw) return { enabled: false };
  let url;
  try { url = new URL(raw); } catch { throw new Error('Prometheus 地址无效'); }
  const loopback = ['localhost', '127.0.0.1', '::1'].includes(url.hostname);
  if (!['http:', 'https:'].includes(url.protocol) || (url.protocol !== 'https:' && !loopback && env.PROMETHEUS_ALLOW_INSECURE_HTTP !== 'true')) throw new Error('Prometheus 必须使用 HTTPS，或显式允许内网 HTTP');
  url.search = ''; url.hash = '';
  return {
    enabled: true,
    url: url.toString().replace(/\/$/, ''),
    token: String(env.PROMETHEUS_BEARER_TOKEN || ''),
    exporterPort: Number(env.PROMETHEUS_EXPORTER_PORT || 9100),
    windowsExporterPort: Number(env.PROMETHEUS_WINDOWS_EXPORTER_PORT || 9182),
    fallbackToSsh: env.PROMETHEUS_SSH_FALLBACK !== 'false',
  };
}

function requestJson(url, config) {
  return new Promise((resolve, reject) => {
    const client = url.protocol === 'https:' ? https : http;
    const request = client.get(url, { headers: config.token ? { Authorization: `Bearer ${config.token}` } : {}, timeout: 8000 }, response => {
      let body = '';
      response.setEncoding('utf8');
      response.on('data', chunk => { if (body.length < 1024 * 1024) body += chunk; });
      response.on('end', () => {
        if (response.statusCode < 200 || response.statusCode >= 300) return reject(new Error(`Prometheus HTTP ${response.statusCode}`));
        try { resolve(JSON.parse(body)); } catch { reject(new Error('Prometheus 返回无效 JSON')); }
      });
    });
    request.on('timeout', () => request.destroy(new Error('Prometheus 请求超时')));
    request.on('error', reject);
  });
}

async function prometheusQuery(config, expression) {
  const url = new URL(`${config.url}/api/v1/query`);
  url.searchParams.set('query', expression);
  const payload = await requestJson(url, config);
  if (payload.status !== 'success') throw new Error(payload.error || 'Prometheus 查询失败');
  const value = payload.data?.result?.[0]?.value?.[1];
  const number = Number(value);
  return Number.isFinite(number) ? number : null;
}

async function collectPrometheusStats(host, config = readPrometheusConfig(), query = prometheusQuery, platform = 'linux') {
  if (!config.enabled) throw new Error('Prometheus 监控未配置');
  const safeHost = String(host || '').trim();
  if (!/^[a-zA-Z0-9._:[\]-]+$/.test(safeHost)) throw new Error('Prometheus 目标主机无效');
  const windows = String(platform || '').toLowerCase() === 'windows';
  const port = Number(windows ? (config.windowsExporterPort || 9182) : config.exporterPort);
  if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('Exporter 端口无效');
  const instance = `${safeHost}:${port}`.replace(/\\/g, '\\\\').replace(/"/g, '\\"');
  const selector = `instance="${instance}"`;
  const expressions = windows ? {
    cpuPercent: `100-(avg(rate(windows_cpu_time_total{${selector},mode="idle"}[2m]))*100)`,
    memoryPercent: `(1-windows_memory_physical_free_bytes{${selector}}/windows_memory_physical_total_bytes{${selector}})*100`,
    memoryUsedBytes: `windows_memory_physical_total_bytes{${selector}}-windows_memory_physical_free_bytes{${selector}}`,
    memoryTotalBytes: `windows_memory_physical_total_bytes{${selector}}`,
    diskPercent: `(1-windows_logical_disk_free_bytes{${selector},volume="C:"}/windows_logical_disk_size_bytes{${selector},volume="C:"})*100`,
    uptimeSeconds: `time()-windows_system_boot_time_timestamp{${selector}}`,
    processes: `windows_system_processes{${selector}}`,
    networkRxRate: `sum(rate(windows_net_bytes_received_total{${selector}}[2m]))`,
    networkTxRate: `sum(rate(windows_net_bytes_sent_total{${selector}}[2m]))`,
  } : {
    cpuPercent: `100-(avg(rate(node_cpu_seconds_total{${selector},mode="idle"}[2m]))*100)`,
    memoryPercent: `(1-node_memory_MemAvailable_bytes{${selector}}/node_memory_MemTotal_bytes{${selector}})*100`,
    memoryUsedBytes: `node_memory_MemTotal_bytes{${selector}}-node_memory_MemAvailable_bytes{${selector}}`,
    memoryTotalBytes: `node_memory_MemTotal_bytes{${selector}}`,
    diskPercent: `(1-node_filesystem_avail_bytes{${selector},mountpoint="/",fstype!~"tmpfs|overlay"}/node_filesystem_size_bytes{${selector},mountpoint="/",fstype!~"tmpfs|overlay"})*100`,
    uptimeSeconds: `time()-node_boot_time_seconds{${selector}}`,
    load1: `node_load1{${selector}}`, load5: `node_load5{${selector}}`, load15: `node_load15{${selector}}`,
    networkRxRate: `sum(rate(node_network_receive_bytes_total{${selector},device!="lo"}[2m]))`,
    networkTxRate: `sum(rate(node_network_transmit_bytes_total{${selector},device!="lo"}[2m]))`,
  };
  const entries = await Promise.all(Object.entries(expressions).map(async ([key, expression]) => [key, await query(config, expression)]));
  const values = Object.fromEntries(entries);
  const formatPercent = value => Number.isFinite(value) ? Math.max(0, Math.min(100, value)).toFixed(1) : null;
  return {
    success: true, backend: windows ? 'prometheus-windows' : 'prometheus', sampledAt: new Date().toISOString(),
    cpuPercent: formatPercent(values.cpuPercent), memoryPercent: formatPercent(values.memoryPercent), diskPercent: Number.isFinite(values.diskPercent) ? Number(formatPercent(values.diskPercent)) : null,
    memoryUsedMb: Number.isFinite(values.memoryUsedBytes) ? values.memoryUsedBytes / 1024 / 1024 : null,
    memoryTotalMb: Number.isFinite(values.memoryTotalBytes) ? values.memoryTotalBytes / 1024 / 1024 : null,
    memoryUsedBytes: Number.isFinite(values.memoryUsedBytes) ? Math.max(0, Math.round(values.memoryUsedBytes)) : null,
    memoryTotalBytes: Number.isFinite(values.memoryTotalBytes) ? Math.max(0, Math.round(values.memoryTotalBytes)) : null,
    uptime: Number.isFinite(values.uptimeSeconds) ? `up ${Math.floor(values.uptimeSeconds)} seconds` : '-',
    uptimeSeconds: Number.isFinite(values.uptimeSeconds) ? Math.max(0, Math.floor(values.uptimeSeconds)) : null,
    // node_exporter exposes running processes, not the panel's total process
    // count contract. Keep this value unknown instead of presenting a lie.
    processes: windows && Number.isFinite(values.processes) ? String(Math.round(values.processes)) : '-',
    load1: Number.isFinite(values.load1) ? String(values.load1) : null, load5: Number.isFinite(values.load5) ? String(values.load5) : null, load15: Number.isFinite(values.load15) ? String(values.load15) : null,
    networkRxRate: values.networkRxRate, networkTxRate: values.networkTxRate, networkRxBytes: null, networkTxBytes: null,
    disks: [],
  };
}

module.exports = { readPrometheusConfig, prometheusQuery, collectPrometheusStats };
