'use strict';

const fs = require('fs');
const path = require('path');
const { mkdirpSync } = require('mkdirp');

const LOG_DIR = path.resolve(process.env.PANEL_LOG_DIR || path.join(__dirname, '..', 'logs'));
mkdirpSync(LOG_DIR);

function normalizeClientIp(value) {
  const ip = String(value || '').trim();
  if (ip === '::1') return '127.0.0.1';
  return ip.startsWith('::ffff:') ? ip.slice(7) : ip;
}

function writeAudit(req, type, target, result) { writeAuditEntry(req.ip, type, target, result); }
function writeAuditEntry(ip, type, target, result) {
  const day = new Date().toISOString().slice(0, 10);
  const entry = { time: new Date().toISOString(), ip: normalizeClientIp(ip), type, target: String(target || ''), result };
  fs.appendFile(path.join(LOG_DIR, `${day}.log`), JSON.stringify(entry) + '\n', () => {});
}

function auditLogger(req, res, next) {
  res.on('finish', () => {
    if (req.method !== 'GET' || req.path === '/api/logs') writeAudit(req, `${req.method} ${req.path}`, req.body?.targetDir || req.query?.path || '', res.statusCode < 400 ? 'success' : 'failed');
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

module.exports = { auditLogger, writeAudit, writeAuditEntry, normalizeClientIp, paginateLogs, readLogs, LOG_DIR };
