'use strict';

/** Builds bounded, host-aware, read-only context from existing repositories. */
const { readLogs } = require('../middleware/logger');
const { sanitizeAIContext, wrapUntrustedContext } = require('./ai-sanitizer');

const RANGE_MS = { latest: 5 * 60 * 1000, '1h': 3600e3, '6h': 21600e3, '24h': 86400e3, '7d': 604800e3 };
function bounded(value, fallback, min, max) { const n = Number(value); return Number.isFinite(n) ? Math.max(min, Math.min(max, Math.floor(n))) : fallback; }
function createAIContextService({ hosts, monitoring, alerts, softwareTasks, transfers, now = () => Date.now(), maxChars = Number(process.env.AI_CONTEXT_MAX_CHARS) || 24000 } = {}) {
  async function host(hostId) {
    if (!hostId) return null; const item = await hosts?.get?.(String(hostId)); if (!item) return null;
    return { id: item.id, name: item.name, address: item.address, os: item.os, environment: item.environment, sshPort: item.sshPort, rdpPort: item.rdpPort, monitorType: item.monitorType, enabled: item.enabled, credentialConfigured: Boolean(item.credentialId), createdAt: item.createdAt, updatedAt: item.updatedAt };
  }
  async function monitoringContext(hostId, range = '1h') {
    if (!hostId || !monitoring) return null; const safeRange = RANGE_MS[range] ? range : '1h'; const to = new Date(now()).toISOString(); const from = new Date(now() - RANGE_MS[safeRange]).toISOString();
    const [latest, summary, disks] = await Promise.all([monitoring.latest(hostId), monitoring.summary(hostId, { from, to }), monitoring.latestDisks(hostId)]);
    const points = safeRange === 'latest' ? [] : await monitoring.history(hostId, { from, to, bucketSeconds: Math.max(60, Math.ceil(RANGE_MS[safeRange] / 18e3)) });
    return { range: safeRange, current: latest, summary, trend: points.slice(-30), disks: disks.slice(0, 5) };
  }
  async function buildAssistantContext(request = {}) {
    const hostId = String(request.hostId || '').trim(); const page = String(request.page || 'overview').slice(0, 80); const range = String(request.range || '1h'); const action = String(request.quickAction || '').slice(0, 80); const result = { page, hostId, range, quickAction: action, generatedAt: new Date(now()).toISOString() };
    result.host = await host(hostId);
    if (hostId && !result.host) { const error = new Error('Host does not exist'); error.code = 'HOST_NOT_FOUND'; throw error; }
    const include = new Set(Array.isArray(request.include) ? request.include : []);
    const inferred = action || page;
    if (include.has('monitoring') || inferred.includes('monitor') || inferred === 'host_analysis') result.monitoring = await monitoringContext(hostId, range);
    if (include.has('alerts') || inferred.includes('alert')) result.alerts = (await alerts?.listInstances?.({ hostId, pageSize: 40 }) || {}).alerts || [];
    if (include.has('softwareTasks') || inferred.includes('software')) result.softwareTasks = (await softwareTasks?.list?.({ hostId, limit: 20 }) || {}).tasks || [];
    if (include.has('transfers') || inferred.includes('transfer')) result.transfers = (await transfers?.list?.({ hostId, limit: 20 }) || {}).tasks || [];
    if (include.has('audit') || inferred.includes('audit')) result.audit = readLogs('', '', 1, 20).logs;
    if (request.includeProcessTop && hostId) result.processHint = 'Process analysis requires an explicit monitoring request and is not executed by the AI layer.';
    const safe = sanitizeAIContext(result); let encoded = JSON.stringify(safe);
    if (encoded.length > maxChars) { safe.truncated = true; delete safe.audit; delete safe.transfers; encoded = JSON.stringify(safe); }
    if (encoded.length > maxChars) { delete safe.softwareTasks; encoded = JSON.stringify(safe); }
    if (encoded.length > maxChars) encoded = `${encoded.slice(0, maxChars)}...[CONTEXT_TRUNCATED]`;
    return { data: safe, text: wrapUntrustedContext(encoded), estimatedChars: encoded.length, truncated: Boolean(safe.truncated || encoded.endsWith('[CONTEXT_TRUNCATED]')) };
  }
  return { buildAssistantContext, getHostContext: host, getMonitoringContext: monitoringContext };
}
module.exports = { createAIContextService, RANGE_MS };
