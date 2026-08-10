/** JWT 鉴权中间件。 */
const jwt = require('jsonwebtoken');
if (process.env.NODE_ENV === 'production' && !process.env.PANEL_JWT_SECRET) throw new Error('生产环境必须配置 PANEL_JWT_SECRET');
const secret = process.env.PANEL_JWT_SECRET || require('crypto').randomBytes(32).toString('hex');
const wsTickets = new Map();
function authMiddleware(req, res, next) {
  const token = (req.headers.authorization || '').replace(/^Bearer\s+/i, '');
  if (!token) return res.status(401).json({ success: false, message: '未登录或登录已过期', code: 'UNAUTHORIZED' });
  try { req.user = jwt.verify(token, secret); next(); } catch { res.status(401).json({ success: false, message: '登录已失效', code: 'UNAUTHORIZED' }); }
}
function signToken(username) { return jwt.sign({ username }, secret, { expiresIn: '2h' }); }
function verifyToken(token) { return jwt.verify(token, secret); }
function issueWsTicket(user) { const ticket = require('crypto').randomBytes(24).toString('base64url'); wsTickets.set(ticket, { user, expiresAt: Date.now() + 60 * 1000 }); return ticket; }
function consumeWsTicket(ticket) { const entry = wsTickets.get(ticket); wsTickets.delete(ticket); if (!entry || entry.expiresAt < Date.now()) throw new Error('WS ticket 已过期'); return entry.user; }
setInterval(() => { const now = Date.now(); wsTickets.forEach((entry, ticket) => { if (entry.expiresAt < now) wsTickets.delete(ticket); }); }, 60 * 1000).unref();
module.exports = { authMiddleware, signToken, verifyToken, issueWsTicket, consumeWsTicket };
