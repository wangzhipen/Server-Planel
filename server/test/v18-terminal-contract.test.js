'use strict';

/** V1.8 static contracts for reconnect, keepalive, resize and history boundaries. */
const assert = require('node:assert/strict');
const fs = require('fs');
const path = require('path');
const test = require('node:test');
const root = path.join(__dirname, '..', '..');
const read = file => fs.readFileSync(path.join(root, file), 'utf8');

test('terminal reconnect uses fresh tickets, offline pause and bounded backoff', () => {
  const terminal = read('js/terminal.js');
  assert.match(terminal, /HostStore\.issueTicket\(session\.cfg\.hostId, 'terminal'\)/);
  assert.match(terminal, /\[1000, 2000, 5000\]/);
  assert.match(terminal, /reconnectAttempts >= 3/);
  assert.match(terminal, /addEventListener\('offline'/);
  assert.match(terminal, /addEventListener\('online'/);
  assert.match(terminal, /message\.type === 'closed'.*session\.status = 'reconnecting'/);
  assert.match(terminal, /authentication\|auth\(\?:entication\)\? failed/);
});

test('server terminal path configures keepalive and rejects unsafe resize ranges', () => {
  const server = read('server/server.js');
  assert.match(server, /keepaliveInterval: 15000/);
  assert.match(server, /keepaliveCountMax: 3/);
  assert.match(server, /rows < 5 \|\| rows > 300 \|\| cols < 20 \|\| cols > 500/);
  assert.match(server, /queueSessionHistory\(\(\) => sshSessionRepository\.finish/);
  assert.match(server, /if \(!sshSessionRepository\) throw new Error\('WebShell session history is unavailable'\)/);
  assert.match(server, /if \(!hostId\) throw new Error\('WebShell requires a saved Host'\)/);
  assert.match(server, /client\._cleanupTerminalSession\?\.\('server_shutdown'\)/);
  assert.match(server, /Promise\.allSettled\(terminalSessionWrites\)/);
});
