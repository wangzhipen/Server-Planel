/** 分接口 IP 限流规则。 */
const rateLimit = require('express-rate-limit');
function createRateLimit(max) { return rateLimit({ windowMs: 60 * 1000, max, standardHeaders: true, legacyHeaders: false, message: { success: false, message: '操作过于频繁', code: 'RATE_LIMITED' } }); }
module.exports = { loginRateLimit: createRateLimit(10), connectionRateLimit: createRateLimit(5), uploadRateLimit: createRateLimit(20) };
