/** JWT 鉴权中间件。 */
const jwt = require('jsonwebtoken');
if (process.env.NODE_ENV === 'production' && !process.env.PANEL_JWT_SECRET) throw new Error('生产环境必须配置 PANEL_JWT_SECRET');
const secret = process.env.PANEL_JWT_SECRET || require('crypto').randomBytes(32).toString('hex');
const wsTickets = new Map();

function configuredAdminUsers() {
  const configured = String(process.env.PANEL_ADMIN_USERS || '').split(',').map(value => value.trim()).filter(Boolean);
  if (configured.length) return new Set(configured);
  if (process.env.PANEL_AUTH_USER) return new Set([String(process.env.PANEL_AUTH_USER).trim()]);
  return null;
}

function isAdminUsername(username) {
  const admins = configuredAdminUsers();
  if (admins) return admins.has(String(username || '').trim());
  // PANEL_AUTH_FILE itself contains the single administrator identity. The
  // login route verifies that stored account before it ever calls signToken.
  return Boolean(process.env.PANEL_AUTH_FILE) || process.env.NODE_ENV !== 'production';
}

function assertAdminIdentity(identity) {
  if (!identity || identity.role !== 'admin' || !isAdminUsername(identity.username)) throw new Error('仅允许管理员访问');
  return identity;
}
function assertAuthenticatedIdentity(identity) {
  if (!identity || !identity.username || !['admin', 'member'].includes(identity.role)) throw new Error('登录身份无效');
  if (identity.role === 'admin') return assertAdminIdentity(identity);
  if (!identity.id) throw new Error('登录身份无效');
  return identity;
}
function authMiddleware(req, res, next) {
  const token = (req.headers.authorization || '').replace(/^Bearer\s+/i, '');
  if (!token) return res.status(401).json({ success: false, message: '未登录或登录已过期', code: 'UNAUTHORIZED' });
  try { req.user = assertAuthenticatedIdentity(jwt.verify(token, secret)); next(); } catch { res.status(401).json({ success: false, message: '未登录或登录已失效', code: 'UNAUTHORIZED' }); }
}
function signToken(username, role = 'admin', id = username) {
  const identity = { id: String(id || username || ''), username: String(username || ''), role };
  assertAuthenticatedIdentity(identity);
  return jwt.sign(identity, secret, { expiresIn: '2h' });
}
function verifyToken(token) { return jwt.verify(token, secret); }
function issueWsTicket(user) { const ticket = require('crypto').randomBytes(24).toString('base64url'); wsTickets.set(ticket, { user, expiresAt: Date.now() + 60 * 1000 }); return ticket; }
function consumeWsTicket(ticket) { const entry = wsTickets.get(ticket); wsTickets.delete(ticket); if (!entry || entry.expiresAt < Date.now()) throw new Error('WS ticket 已过期'); return entry.user; }
setInterval(() => { const now = Date.now(); wsTickets.forEach((entry, ticket) => { if (entry.expiresAt < now) wsTickets.delete(ticket); }); }, 60 * 1000).unref();
module.exports = { authMiddleware, signToken, verifyToken, issueWsTicket, consumeWsTicket, isAdminUsername, assertAdminIdentity, assertAuthenticatedIdentity };
