/** JSON Lines 操作审计日志。 */
const fs = require('fs');
const path = require('path');
const { mkdirpSync } = require('mkdirp');
const LOG_DIR = path.join(__dirname, '..', 'logs');
mkdirpSync(LOG_DIR);
function writeAudit(req, type, target, result) {
  writeAuditEntry(req.ip, type, target, result);
}
function normalizeClientIp(value) {
  const ip = String(value || '').trim();
  if (ip === '::1') return '127.0.0.1';
  return ip.startsWith('::ffff:') ? ip.slice(7) : ip;
}
function writeAuditEntry(ip, type, target, result) {
  const day = new Date().toISOString().slice(0, 10);
  const entry = { time: new Date().toISOString(), ip: normalizeClientIp(ip), type, target: String(target || ''), result };
  fs.appendFile(path.join(LOG_DIR, `${day}.log`), JSON.stringify(entry) + '\n', () => {});
}
function auditLogger(req, res, next) { res.on('finish', () => { if (req.method !== 'GET' || req.path === '/api/logs') writeAudit(req, `${req.method} ${req.path}`, req.body?.targetDir || req.query?.path || '', res.statusCode < 400 ? 'success' : 'failed'); }); next(); }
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
function readLogs(type, result, page = 1, pageSize = 20) {
  const file = path.join(LOG_DIR, `${new Date().toISOString().slice(0, 10)}.log`);
  if (!fs.existsSync(file)) return paginateLogs([], page, pageSize);
  const rows = fs.readFileSync(file, 'utf8').trim().split('\n').filter(Boolean)
    .map(line => { const item = JSON.parse(line); return { ...item, ip: normalizeClientIp(item.ip) }; })
    .filter(item => (!type || item.type.includes(type)) && (!result || item.result === result)).reverse();
  return paginateLogs(rows, page, pageSize);
}
module.exports = { auditLogger, writeAudit, writeAuditEntry, normalizeClientIp, paginateLogs, readLogs, LOG_DIR };
