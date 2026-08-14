'use strict';

const express = require('express');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { signToken, authMiddleware } = require('../middleware/auth');
const { loginRateLimit } = require('../middleware/rateLimit');
const { writeAudit } = require('../middleware/logger');

const AUTH_FILE = process.env.PANEL_AUTH_FILE || '';

function readStoredCredentials() {
  if (!AUTH_FILE || !fs.existsSync(AUTH_FILE)) return null;
  try { return JSON.parse(fs.readFileSync(AUTH_FILE, 'utf8')); } catch { return null; }
}

function hashPassword(password, salt = crypto.randomBytes(16).toString('base64')) {
  return new Promise((resolve, reject) => crypto.scrypt(password, salt, 64, (error, key) => error ? reject(error) : resolve({ salt, hash: key.toString('base64') })));
}

async function verifyPassword(username, password) {
  const stored = readStoredCredentials();
  if (stored) {
    if (username !== stored.username || (stored.role && stored.role !== 'admin') || !stored.salt || !stored.hash) return false;
    const derived = await hashPassword(password, stored.salt);
    const actual = Buffer.from(derived.hash, 'base64');
    const expected = Buffer.from(stored.hash, 'base64');
    return actual.length === expected.length && crypto.timingSafeEqual(actual, expected);
  }
  const expectedUser = process.env.PANEL_AUTH_USER;
  const expectedPassword = process.env.PANEL_AUTH_PASSWORD;
  if (!expectedUser || !expectedPassword || username !== expectedUser) return false;
  const input = Buffer.from(password || '');
  const expected = Buffer.from(expectedPassword);
  return input.length === expected.length && crypto.timingSafeEqual(input, expected);
}

function createAuthRouter({ getUserAccessService = () => null } = {}) {
  const router = express.Router();
  router.post('/login', loginRateLimit, async (req, res) => {
    const { username, password = '' } = req.body || {};
    let identity = null;
    if (await verifyPassword(username, password)) identity = { id: username, username, role: 'admin' };
    else {
      try { identity = await getUserAccessService()?.authenticate(username, password); }
      catch { return res.status(503).json({ success: false, message: '用户数据暂不可用', code: 'USER_ACCESS_UNAVAILABLE' }); }
    }
    if (!identity) {
      writeAudit(req, 'POST /api/auth/login', username, 'failed');
      return res.status(401).json({ success: false, message: '用户名或密码错误' });
    }
    writeAudit(req, 'POST /api/auth/login', username, 'success');
    try {
      const token = signToken(identity.username, identity.role, identity.id);
      res.json({ success: true, token, id: identity.id, username: identity.username, role: identity.role });
    } catch (error) {
      writeAudit(req, 'POST /api/auth/login', username, 'failed');
      res.status(403).json({ success: false, message: error.message });
    }
  });

  router.get('/me', authMiddleware, (req, res) => {
    res.json({ success: true, authenticated: true, id: req.user.id, username: req.user.username, role: req.user.role });
  });

  router.get('/users', authMiddleware, async (req, res) => {
    if (req.user.role !== 'admin') return res.status(403).json({ success: false, message: '仅管理员可管理用户', code: 'ADMIN_REQUIRED' });
    try { res.json({ success: true, users: await getUserAccessService().listUsers() }); }
    catch { res.status(503).json({ success: false, message: '用户数据暂不可用', code: 'USER_ACCESS_UNAVAILABLE' }); }
  });
  router.post('/users', authMiddleware, async (req, res) => {
    if (req.user.role !== 'admin') return res.status(403).json({ success: false, message: '仅管理员可管理用户', code: 'ADMIN_REQUIRED' });
    try { res.status(201).json({ success: true, user: await getUserAccessService().createUser(req.body || {}) }); }
    catch (error) { res.status(400).json({ success: false, message: error.message, code: 'USER_CREATE_FAILED' }); }
  });
  router.put('/users/:id/hosts', authMiddleware, async (req, res) => {
    if (req.user.role !== 'admin') return res.status(403).json({ success: false, message: '仅管理员可管理用户', code: 'ADMIN_REQUIRED' });
    try { res.json({ success: true, hostIds: await getUserAccessService().assignHosts(req.params.id, Array.isArray(req.body?.hostIds) ? req.body.hostIds : []) }); }
    catch (error) { res.status(400).json({ success: false, message: error.message, code: 'USER_HOST_ASSIGNMENT_FAILED' }); }
  });

  router.post('/change-password', authMiddleware, async (req, res) => {
    const { currentPassword = '', newPassword = '' } = req.body || {};
    if (newPassword.length < 12) return res.status(400).json({ success: false, message: '新密码至少需要 12 个字符' });
    if (req.user.role === 'member') {
      try {
        await getUserAccessService().changePassword(req.user.id, currentPassword, newPassword);
        writeAudit(req, 'POST /api/auth/change-password', req.user.username, 'success');
        return res.json({ success: true, message: '密码已更新，将在下次登录时生效' });
      } catch (error) {
        writeAudit(req, 'POST /api/auth/change-password', req.user.username, 'failed');
        const status = error.code === 'CURRENT_PASSWORD_INVALID' ? 401 : error.code === 'PASSWORD_TOO_SHORT' ? 400 : 503;
        return res.status(status).json({ success: false, message: error.message, code: error.code || 'PASSWORD_CHANGE_FAILED' });
      }
    }
    if (!(await verifyPassword(req.user.username, currentPassword))) {
      writeAudit(req, 'POST /api/auth/change-password', req.user.username, 'failed');
      return res.status(401).json({ success: false, message: '当前密码不正确' });
    }
    if (!AUTH_FILE) return res.status(503).json({ success: false, message: '服务端未配置 PANEL_AUTH_FILE，暂不支持修改密码' });
    try {
      const credentials = { username: req.user.username, role: 'admin', ...(await hashPassword(newPassword)), updatedAt: new Date().toISOString() };
      fs.mkdirSync(path.dirname(AUTH_FILE), { recursive: true });
      const temp = `${AUTH_FILE}.tmp`;
      fs.writeFileSync(temp, JSON.stringify(credentials), { mode: 0o600 });
      fs.renameSync(temp, AUTH_FILE);
      writeAudit(req, 'POST /api/auth/change-password', req.user.username, 'success');
      res.json({ success: true, message: '密码已更新，将在下次登录时生效' });
    } catch { res.status(500).json({ success: false, message: '密码更新失败' }); }
  });
  return router;
}

module.exports = createAuthRouter;
