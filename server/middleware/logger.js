'use strict';

const fs = require('fs');
const path = require('path');
const { mkdirpSync } = require('mkdirp');

const LOG_DIR = path.resolve(process.env.PANEL_LOG_DIR || path.join(__dirname, '..', 'logs'));
mkdirpSync(LOG_DIR);
const SENSITIVE_FIELDS = /password|passwd|private_?key|authorization|token|jwt|api_?key|secret|cookie|credential|ticket/i;

function sanitizeForLog(value, depth = 0, seen = new WeakSet()) {
  if (depth > 6) return '[MAX_DEPTH]';
  if (value === null || typeof value === 'number' || typeof value === 'boolean') return value;
  if (typeof value === 'string') return value.length > 2048 ? `${value.slice(0, 2048)}...[TRUNCATED]` : value;
  if (Buffer.isBuffer(value)) return `[Buffer:${value.length}]`;
  if (value instanceof Error) return { name: value.name, message: String(value.message || '').slice(0, 2048), code: value.code || undefined };
  if (typeof value !== 'object') return String(value);
  if (seen.has(value)) return '[CIRCULAR]';
  seen.add(value);
  if (Array.isArray(value)) return value.slice(0, 100).map(item => sanitizeForLog(item, depth + 1, seen));
  const safe = {};
  Object.keys(value).slice(0, 100).forEach(key => { safe[key] = SENSITIVE_FIELDS.test(key) ? '[REDACTED]' : sanitizeForLog(value[key], depth + 1, seen); });
  return safe;
}

function auditIdentity(type) {
  const [method = '', ...pathParts] = String(type || '').split(' '); const route = pathParts.join(' ');
  const module = route.includes('/files') ? 'files' : route.includes('/upload') ? 'upload' : route.includes('/terminal') ? 'terminal' : route.includes('/server-stats') ? 'monitor' : route.includes('/software') ? 'software' : route.includes('/auth') ? 'auth' : route.includes('/admin') ? 'admin' : 'api';
  const action = route.includes('/login') ? 'login' : route.includes('/rename') ? 'rename' : route.includes('/move') ? 'move' : method === 'DELETE' ? 'delete' : route.includes('/upload') ? 'upload' : route.includes('/server-stats') ? 'monitor_read' : method === 'GET' ? 'list' : method.toLowerCase();
  return { method, path: route, module, action };
}

function normalizeClientIp(value) {
  const ip = String(value || '').trim();
  if (ip === '::1') return '127.0.0.1';
  return ip.startsWith('::ffff:') ? ip.slice(7) : ip;
}

function writeAudit(req, type, target, result, details = {}) {
  writeAuditEntry(req.ip, type, target, result, {
    requestId: req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}`,
    username: req.user?.username || '', method: req.method || '', path: req.path || '', statusCode: req.res?.statusCode, ...details,
  });
}
function writeAuditEntry(ip, type, target, result, details = {}) {
  const day = new Date().toISOString().slice(0, 10);
  const identity = auditIdentity(type);
  const entry = { timestamp: new Date().toISOString(), time: new Date().toISOString(), requestId: details.requestId || '', username: details.username || '', userId: details.userId || '', ip: normalizeClientIp(ip), method: details.method || identity.method, path: details.path || identity.path, module: details.module || identity.module, action: details.action || identity.action, hostId: details.hostId || '', host: details.host || '', type, target: sanitizeForLog(String(target || '')), result, statusCode: details.statusCode || undefined, reason: sanitizeForLog(details.reason || ''), details: details.details ? sanitizeForLog(details.details) : undefined };
  Object.keys(entry).forEach(key => { if (entry[key] === undefined || entry[key] === '') delete entry[key]; });
  fs.appendFile(path.join(LOG_DIR, `${day}.log`), JSON.stringify(entry) + '\n', error => {
    if (error) console.error('[AUDIT_WRITE_FAILED]', JSON.stringify({ path: LOG_DIR, error: error.message, code: error.code, requestId: entry.requestId || '' }));
  });
}

function auditLogger(req, res, next) {
  res.on('finish', () => {
    if (!req.auditRecorded && (req.method !== 'GET' || req.path === '/api/logs')) writeAudit(req, `${req.method} ${req.path}`, req.body?.targetDir || req.body?.path || req.query?.path || '', res.statusCode < 400 ? 'success' : 'failed', { statusCode: res.statusCode, reason: res.statusCode >= 400 ? `HTTP_${res.statusCode}` : '' });
  });
  next();
}

function paginateLogs(rows, page = 1, pageSize = 20) {
  const safePageSize = Math.min(100, Math.max(1, Number(pageSize) || 20));
  const total = rows.length;
  const totalPages = Math.max(1, Math.ceil(total / safePageSize));
  const safePage = Math.min(totalPages, Math.max(1, Number(page) || 1));
  const start = (safePage - 1) * safePageSize;
  const logs = rows.slice(start, start + safePageSize);
  const successCount = rows.filter(item => item.result === 'success').length;
  return { logs, total, successCount, failedCount: total - successCount, page: safePage, pageSize: safePageSize, totalPages };
}

function readLogFiles() {
  if (!fs.existsSync(LOG_DIR)) return [];
  return fs.readdirSync(LOG_DIR).filter(name => /^\d{4}-\d{2}-\d{2}\.log$/.test(name)).map(name => path.join(LOG_DIR, name));
}

function readLogs(type, result, page = 1, pageSize = 20) {
  const rows = [];
  for (const file of readLogFiles()) {
    let content;
    try { content = fs.readFileSync(file, 'utf8'); } catch { continue; }
    for (const line of content.split(/\r?\n/).filter(Boolean)) {
      try {
        const item = JSON.parse(line);
        const normalized = { ...item, ip: normalizeClientIp(item.ip) };
        if ((!type || String(normalized.type || '').includes(type)) && (!result || normalized.result === result)) rows.push(normalized);
      } catch { /* skip malformed historical rows */ }
    }
  }
  rows.sort((a, b) => String(b.time || '').localeCompare(String(a.time || '')));
  return paginateLogs(rows, page, pageSize);
}

module.exports = { auditLogger, writeAudit, writeAuditEntry, normalizeClientIp, paginateLogs, readLogs, sanitizeForLog, LOG_DIR };
