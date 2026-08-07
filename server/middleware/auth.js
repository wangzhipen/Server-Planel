/** JWT 鉴权中间件。 */
const jwt = require('jsonwebtoken');
const secret = process.env.PANEL_JWT_SECRET || require('crypto').randomBytes(32).toString('hex');
function authMiddleware(req, res, next) {
  const token = (req.headers.authorization || '').replace(/^Bearer\s+/i, '');
  if (!token) return res.status(401).json({ success: false, message: '未登录或登录已过期', code: 'UNAUTHORIZED' });
  try { req.user = jwt.verify(token, secret); next(); } catch { res.status(401).json({ success: false, message: '登录已失效', code: 'UNAUTHORIZED' }); }
}
function signToken(username) { return jwt.sign({ username }, secret, { expiresIn: '2h' }); }
function verifyToken(token) { return jwt.verify(token, secret); }
module.exports = { authMiddleware, signToken, verifyToken };
