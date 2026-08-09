const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');

const { createConcurrencyLimit } = require('../middleware/rateLimit');

function response() {
  const res = new EventEmitter();
  res.status = code => { res.statusCode = code; return res; };
  res.json = body => { res.body = body; return res; };
  return res;
}

test('software probe concurrency guard releases slots and rejects excess work', () => {
  const guard = createConcurrencyLimit(2, req => req.user.username);
  const request = { user: { username: 'operator' } };
  const first = response();
  const second = response();
  const third = response();
  let admitted = 0;

  guard(request, first, () => { admitted += 1; });
  guard(request, second, () => { admitted += 1; });
  guard(request, third, () => { admitted += 1; });

  assert.equal(admitted, 2);
  assert.equal(third.statusCode, 429);
  assert.equal(third.body.code, 'CONCURRENCY_LIMITED');

  first.emit('finish');
  const fourth = response();
  guard(request, fourth, () => { admitted += 1; });
  assert.equal(admitted, 3);
});
