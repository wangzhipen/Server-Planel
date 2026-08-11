'use strict';

const test = require('node:test');
const assert = require('node:assert/strict');
const express = require('express');
const http = require('node:http');
const { connectionRateLimit, createRateLimit } = require('../middleware/rateLimit');

function post(port) {
  return new Promise((resolve, reject) => {
    const request = http.request({ host: '127.0.0.1', port, path: '/test-connection', method: 'POST', headers: { Connection: 'close' } }, response => {
      let body = '';
      response.on('data', chunk => { body += chunk; });
      response.on('end', () => resolve({ status: response.statusCode, headers: response.headers, json: () => JSON.parse(body || '{}') }));
    });
    request.on('error', reject);
    request.end();
  });
}

test('normal host workflows can perform ten connection checks in one minute', async () => {
  const app = express();
  app.post('/test-connection', connectionRateLimit, (_req, res) => res.json({ success: true }));
  const server = app.listen(0, '127.0.0.1');
  await new Promise(resolve => server.once('listening', resolve));
  try {
    const address = server.address();
    const statuses = [];
    for (let index = 0; index < 10; index += 1) {
      const response = await post(address.port);
      statuses.push(response.status);
    }
    assert.deepEqual(statuses, Array(10).fill(200));
  } finally {
    await new Promise(resolve => server.close(resolve));
  }
});

test('connection rate limit returns an explicit retry window after the allowance', async () => {
  const app = express();
  app.post('/test-connection', createRateLimit(30), (_req, res) => res.json({ success: true }));
  const server = app.listen(0, '127.0.0.1');
  await new Promise(resolve => server.once('listening', resolve));
  try {
    const address = server.address();
    const statuses = [];
    let response;
    for (let index = 0; index < 31; index += 1) {
      response = await post(address.port);
      statuses.push(response.status);
    }
    assert.deepEqual(statuses.slice(0, 30), Array(30).fill(200));
    assert.equal(response.status, 429);
    assert.ok(Number(response.headers['retry-after']) > 0);
    assert.equal(response.json().code, 'RATE_LIMITED');
  } finally {
    await new Promise(resolve => server.close(resolve));
  }
});
