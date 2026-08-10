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
function readLogs(type, result, limit = 500) { const file = path.join(LOG_DIR, `${new Date().toISOString().slice(0, 10)}.log`); if (!fs.existsSync(file)) return []; return fs.readFileSync(file, 'utf8').trim().split('\n').filter(Boolean).map(line => { const item = JSON.parse(line); return { ...item, ip: normalizeClientIp(item.ip) }; }).filter(item => (!type || item.type.includes(type)) && (!result || item.result === result)).reverse().slice(0, Math.min(Number(limit) || 500, 1000)); }
module.exports = { auditLogger, writeAudit, writeAuditEntry, normalizeClientIp, readLogs, LOG_DIR };
