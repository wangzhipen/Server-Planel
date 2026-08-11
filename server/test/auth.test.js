/** 鉴权 Token 与一次性 WebSocket ticket 的基础回归测试。 */
process.env.PANEL_JWT_SECRET = 'test-secret-only';
const test = require('node:test');
const assert = require('node:assert/strict');
const { signToken, verifyToken, issueWsTicket, consumeWsTicket } = require('../middleware/auth');

test('signed JWT can be verified', () => {
  const payload = verifyToken(signToken('tester'));
  assert.equal(payload.username, 'tester');
  assert.equal(payload.role, 'admin');
});

test('admin identity rejects non-admin token roles', () => {
  const { assertAdminIdentity } = require('../middleware/auth');
  assert.throws(() => assertAdminIdentity({ username: 'tester', role: 'user' }), /管理员/);
});

test('production auth-file deployments treat the stored account as the administrator', () => {
  const { isAdminUsername } = require('../middleware/auth');
  const previousNodeEnv = process.env.NODE_ENV;
  const previousAuthFile = process.env.PANEL_AUTH_FILE;
  const previousAuthUser = process.env.PANEL_AUTH_USER;
  const previousAdminUsers = process.env.PANEL_ADMIN_USERS;
  process.env.NODE_ENV = 'production';
  process.env.PANEL_AUTH_FILE = 'C:\\server-panel\\auth.json';
  delete process.env.PANEL_AUTH_USER;
  delete process.env.PANEL_ADMIN_USERS;
  try { assert.equal(isAdminUsername('stored-admin'), true); }
  finally {
    if (previousNodeEnv === undefined) delete process.env.NODE_ENV; else process.env.NODE_ENV = previousNodeEnv;
    if (previousAuthFile === undefined) delete process.env.PANEL_AUTH_FILE; else process.env.PANEL_AUTH_FILE = previousAuthFile;
    if (previousAuthUser === undefined) delete process.env.PANEL_AUTH_USER; else process.env.PANEL_AUTH_USER = previousAuthUser;
    if (previousAdminUsers === undefined) delete process.env.PANEL_ADMIN_USERS; else process.env.PANEL_ADMIN_USERS = previousAdminUsers;
  }
});

test('WebSocket ticket is single use', () => {
  const ticket = issueWsTicket({ username: 'tester' });
  assert.equal(consumeWsTicket(ticket).username, 'tester');
  assert.throws(() => consumeWsTicket(ticket), /ticket/);
});
