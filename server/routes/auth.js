'use strict';

const express = require('express');
const fs = require('fs');
const path = require('path');
const crypto = require('crypto');
const { signToken, authMiddleware } = require('../middleware/auth');
const { loginRateLimit } = require('../middleware/rateLimit');
const { writeAudit } = require('../middleware/logger');

const router = express.Router();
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

router.post('/login', loginRateLimit, async (req, res) => {
  const { username, password = '' } = req.body || {};
  const expectedUser = process.env.PANEL_AUTH_USER;
  if (!AUTH_FILE && !expectedUser) {
    writeAudit(req, 'POST /api/auth/login', username, 'failed');
    return res.status(503).json({ success: false, message: '服务端尚未配置登录凭据' });
  }
  if (!(await verifyPassword(username, password))) {
    writeAudit(req, 'POST /api/auth/login', username, 'failed');
    return res.status(401).json({ success: false, message: '用户名或密码错误' });
  }
  writeAudit(req, 'POST /api/auth/login', username, 'success');
  try {
    const token = signToken(username, 'admin');
    res.json({ success: true, token, username, role: 'admin' });
  } catch (error) {
    writeAudit(req, 'POST /api/auth/login', username, 'failed');
    res.status(403).json({ success: false, message: error.message });
  }
});

router.get('/me', authMiddleware, (req, res) => {
  res.json({ success: true, authenticated: true, username: req.user.username, role: req.user.role });
});

router.post('/change-password', authMiddleware, async (req, res) => {
  const { currentPassword = '', newPassword = '' } = req.body || {};
  if (newPassword.length < 12) return res.status(400).json({ success: false, message: '新密码至少需要 12 个字符' });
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

module.exports = router;
