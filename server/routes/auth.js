/** 登录路由，账户信息必须通过环境变量提供。 */
const express = require('express');
const { signToken } = require('../middleware/auth');
const { loginRateLimit } = require('../middleware/rateLimit');
const { writeAudit } = require('../middleware/logger');
const router = express.Router();
router.post('/login', loginRateLimit, (req, res) => {
  const { username, password } = req.body || {};
  const expectedUser = process.env.PANEL_AUTH_USER;
  const expectedPassword = process.env.PANEL_AUTH_PASSWORD;
  if (!expectedUser || !expectedPassword) { writeAudit(req, 'POST /api/auth/login', username, 'failed'); return res.status(503).json({ success: false, message: '服务端尚未配置 PANEL_AUTH_USER 和 PANEL_AUTH_PASSWORD' }); }
  if (username !== expectedUser || password !== expectedPassword) { writeAudit(req, 'POST /api/auth/login', username, 'failed'); return res.status(401).json({ success: false, message: '用户名或密码错误' }); }
  writeAudit(req, 'POST /api/auth/login', username, 'success');
  res.json({ success: true, token: signToken(username) });
});
module.exports = router;
