/** 分接口 IP 限流规则。 */
const rateLimit = require('express-rate-limit');
function createRateLimit(max) { return rateLimit({ windowMs: 60 * 1000, max, standardHeaders: true, legacyHeaders: false, message: { success: false, message: '操作过于频繁', code: 'RATE_LIMITED' } }); }
function envLimit(name, fallback, min, max) {
  const value = Number(process.env[name] || fallback);
  return Number.isInteger(value) ? Math.max(min, Math.min(max, value)) : fallback;
}

function createConcurrencyLimit(max, keyFromRequest = req => req.user?.username || req.ip || 'unknown') {
  const active = new Map();
  return (req, res, next) => {
    const key = keyFromRequest(req);
    const current = active.get(key) || 0;
    if (current >= max) {
      return res.status(429).json({ success: false, message: '并发操作过多，请等待当前任务完成', code: 'CONCURRENCY_LIMITED' });
    }
    active.set(key, current + 1);
    let released = false;
    const release = () => {
      if (released) return;
      released = true;
      const remaining = Math.max(0, (active.get(key) || 1) - 1);
      if (remaining) active.set(key, remaining); else active.delete(key);
    };
    res.once('finish', release);
    res.once('close', release);
    next();
  };
}

module.exports = {
  createRateLimit,
  loginRateLimit: createRateLimit(10),
  connectionRateLimit: createRateLimit(envLimit('CONNECTION_RATE_LIMIT_MAX', 30, 10, 120)),
  uploadRateLimit: createRateLimit(20),
  softwareProbeRateLimit: createRateLimit(20),
  softwareProbeConcurrencyLimit: createConcurrencyLimit(2),
  createConcurrencyLimit,
};
