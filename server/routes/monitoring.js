'use strict';

/** Authenticated host-scoped history and resource analysis API for V1.4 monitoring. */
const express = require('express');
const { normalizeMonitoringSample } = require('../services/monitoring-sample');

const RANGE_SECONDS = { '1h': 3600, '6h': 21600, '24h': 86400, '7d': 604800 };
const BUCKET_SECONDS = { '1h': 60, '6h': 300, '24h': 600, '7d': 3600 };

function apiError(req, res, status, code, message) { return res.status(status).json({ success: false, code, message, requestId: req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}` }); }
function resolveRange(value, now = Date.now()) {
  const range = String(value || '1h');
  if (!Object.hasOwn(RANGE_SECONDS, range)) { const error = new Error('监控历史时间范围无效'); error.code = 'MONITOR_HISTORY_INVALID_RANGE'; throw error; }
  return { range, from: new Date(now - RANGE_SECONDS[range] * 1000).toISOString(), to: new Date(now).toISOString(), bucketSeconds: BUCKET_SECONDS[range] };
}

function resolveCurrentSample(host, agent, persistedSample) {
  return host?.connectionMode === 'agent' && agent?.metrics
    ? normalizeMonitoringSample(agent.metrics, { hostId: host.id, source: 'agent' })
    : persistedSample;
}

function createMonitoringRouter({ hosts, agents = null, monitoring, collector, resolveHostConnection, writeAuditEntry = () => {}, now = Date.now }) {
  const router = express.Router();
  const audit = (req, action, result, hostId) => writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, hostId || '-', result, { username: req.user?.username, userId: req.user?.username, method: req.method, path: req.path, module: 'monitoring', action, hostId });
  const readHost = async (req, res) => {
    const host = await hosts.get(req.params.hostId);
    if (!host) { apiError(req, res, 404, 'HOST_NOT_FOUND', '主机不存在'); return null; }
    if (!host.enabled) { apiError(req, res, 409, 'HOST_DISABLED', '主机已禁用'); return null; }
    if (host.monitorType === 'none') { apiError(req, res, 409, 'MONITOR_NOT_ENABLED', '该主机未启用监控'); return null; }
    return host;
  };
  router.get('/hosts/:hostId/monitor/current', async (req, res) => {
    try {
      const host = await readHost(req, res); if (!host) return;
      const [persistedSample, agent] = await Promise.all([monitoring.latest(host.id), host.connectionMode === 'agent' ? agents?.publicForHost(host.id) : null]);
      const sample = resolveCurrentSample(host, agent, persistedSample);
      const online = host.connectionMode !== 'agent' || agent?.connectionStatus === 'online';
      audit(req, 'monitor.current.read', sample ? 'success' : 'empty', host.id);
      return res.json({ success: true, hostId: host.id, sample, source: sample?.source || sample?.collectorType || null, realtime: Boolean(sample && online), agent: agent ? { agentId: agent.agentId, connectionStatus: agent.connectionStatus, lastHeartbeat: agent.lastHeartbeat, agentVersion: agent.agentVersion } : null });
    } catch (error) { audit(req, 'monitor.current.read', 'failed', req.params.hostId); return apiError(req, res, 500, 'MONITOR_CURRENT_UNAVAILABLE', error.message || '当前监控数据不可用'); }
  });
  router.get('/hosts/:hostId/monitor/history', async (req, res) => {
    try { const host = await readHost(req, res); if (!host) return; const range = resolveRange(req.query.range, now()); const points = await monitoring.history(host.id, range); audit(req, 'monitor.history.read', 'success', host.id); res.json({ success: true, hostId: host.id, range: range.range, points }); }
    catch (error) { audit(req, 'monitor.history.read', 'failed', req.params.hostId); apiError(req, res, error.code === 'MONITOR_HISTORY_INVALID_RANGE' ? 400 : 500, error.code || 'MONITOR_HISTORY_UNAVAILABLE', error.message || '监控历史不可用'); }
  });
  router.get('/hosts/:hostId/monitor/summary', async (req, res) => {
    try { const host = await readHost(req, res); if (!host) return; const range = resolveRange(req.query.range, now()); const summary = await monitoring.summary(host.id, range); audit(req, 'monitor.summary.read', 'success', host.id); res.json({ success: true, hostId: host.id, range: range.range, summary }); }
    catch (error) { audit(req, 'monitor.summary.read', 'failed', req.params.hostId); apiError(req, res, error.code === 'MONITOR_HISTORY_INVALID_RANGE' ? 400 : 500, error.code || 'MONITOR_SUMMARY_UNAVAILABLE', error.message || '监控摘要不可用'); }
  });
  router.get('/hosts/:hostId/monitor/disks', async (req, res) => {
    try { const host = await readHost(req, res); if (!host) return; const disks = await monitoring.latestDisks(host.id); audit(req, 'monitor.disks.read', 'success', host.id); res.json({ success: true, hostId: host.id, disks }); }
    catch (error) { audit(req, 'monitor.disks.read', 'failed', req.params.hostId); apiError(req, res, 500, 'MONITOR_DATA_UNAVAILABLE', '磁盘监控数据不可用'); }
  });
  router.get('/hosts/:hostId/monitor/events', async (req, res) => {
    try { const host = await readHost(req, res); if (!host) return; const events = await monitoring.recentEvents(host.id, 20); audit(req, 'monitor.events.read', 'success', host.id); res.json({ success: true, hostId: host.id, events }); }
    catch (error) { audit(req, 'monitor.events.read', 'failed', req.params.hostId); apiError(req, res, 500, 'MONITOR_DATA_UNAVAILABLE', '监控事件不可用'); }
  });
  router.get('/hosts/:hostId/monitor/processes', async (req, res) => {
    const sort = String(req.query.sort || 'cpu'); const limit = Number(req.query.limit || 10);
    if (!['cpu', 'memory'].includes(sort) || !Number.isInteger(limit) || limit < 1 || limit > 50) return apiError(req, res, 400, 'MONITOR_PROCESS_INVALID_QUERY', '进程分析参数无效');
    try {
      const host = await readHost(req, res); if (!host) return;
      if (host.connectionMode === 'agent') {
        const agent = await agents?.publicForHost(host.id); const rows = agent?.metrics?.processTop || [];
        const processes = [...rows].sort((left, right) => sort === 'memory' ? right.memoryBytes - left.memoryBytes : right.cpuPercent - left.cpuPercent).slice(0, limit);
        audit(req, 'monitor.processes.read', 'success', host.id); return res.json({ success: true, hostId: host.id, sort, source: 'agent', available: Boolean(rows.length), sampledAt: agent?.lastHeartbeat || null, processes });
      }
      const connection = await resolveHostConnection(host.id, 'monitor'); const processes = await collector.processes(connection, { sort, limit }); audit(req, 'monitor.processes.read', 'success', host.id); res.json({ success: true, hostId: host.id, sort, source: 'ssh', available: true, processes });
    }
    catch (error) { audit(req, 'monitor.processes.read', 'failed', req.params.hostId); apiError(req, res, 502, 'MONITOR_COLLECTION_FAILED', '进程监控采集失败'); }
  });
  return router;
}

module.exports = { createMonitoringRouter, resolveRange, resolveCurrentSample, RANGE_SECONDS, BUCKET_SECONDS };
