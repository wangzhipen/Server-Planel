/** 鉴权 Token 与一次性 WebSocket ticket 的基础回归测试。 */
process.env.PANEL_JWT_SECRET = 'test-secret-only';
const test = require('node:test');
const assert = require('node:assert/strict');
const { signToken, verifyToken, issueWsTicket, consumeWsTicket } = require('../middleware/auth');

test('signed JWT can be verified', () => {
  const payload = verifyToken(signToken('tester'));
  assert.equal(payload.username, 'tester');
});

test('WebSocket ticket is single use', () => {
  const ticket = issueWsTicket({ username: 'tester' });
  assert.equal(consumeWsTicket(ticket).username, 'tester');
  assert.throws(() => consumeWsTicket(ticket), /ticket/);
});
