const test = require('node:test');
const assert = require('node:assert/strict');
const { EventEmitter } = require('node:events');
const { readRemoteDesktopConfig, buildRemoteDesktopLaunch, createGuacamoleJsonToken, probeRemoteDesktopTarget } = require('../remote-desktop');

const jsonSecret = '00112233445566778899aabbccddeeff';

test('remote desktop config requires HTTPS in production and strips fragments', () => {
  const config = readRemoteDesktopConfig({ NODE_ENV: 'production', REMOTE_DESKTOP_URL: 'https://guac.example/#/client/old', REMOTE_DESKTOP_PROVIDER: 'guacamole-json', GUACAMOLE_JSON_SECRET: jsonSecret });
  assert.equal(config.url, 'https://guac.example');
  assert.equal(config.provider, 'guacamole-json');
  assert.throws(() => readRemoteDesktopConfig({ NODE_ENV: 'production', REMOTE_DESKTOP_URL: 'http://guac.example' }), /HTTPS/);
  assert.throws(() => readRemoteDesktopConfig({ NODE_ENV: 'production', REMOTE_DESKTOP_URL: 'https://admin:secret@guac.example' }), /凭据/);
});

test('Windows RDP reachability can be verified independently from OpenSSH', async () => {
  const connect = options => {
    assert.deepEqual(options, { host: 'win.example', port: 3389 });
    const socket = new EventEmitter();
    socket.setTimeout = () => {};
    socket.destroy = () => {};
    process.nextTick(() => socket.emit('connect'));
    return socket;
  };
  const result = await probeRemoteDesktopTarget({ host: 'win.example', port: 3389 }, connect);
  assert.equal(result.success, true);
});

test('remote desktop launch contains target metadata but never credentials', () => {
  const config = { enabled: true, url: 'https://guac.example/client', protocol: 'rdp', jsonSecret, tokenTtlMs: 60_000 };
  const url = buildRemoteDesktopLaunch(config, { host: 'win.example', username: 'Administrator', password: 'Rdp-Secret', protocol: 'rdp', port: 3389 }, { username: 'panel-admin' });
  const launchUrl = new URL(url);
  assert.deepEqual([...launchUrl.searchParams.keys()], ['data']);
  assert.ok(launchUrl.searchParams.get('data'));
  assert.notEqual(launchUrl.searchParams.get('data'), Buffer.from(JSON.stringify({ host: 'win.example', username: 'Administrator', password: 'Rdp-Secret' })).toString('base64'));
  assert.throws(() => buildRemoteDesktopLaunch(config, { host: 'bad;host', password: 'secret', protocol: 'rdp' }), /目标无效/);
  assert.throws(() => buildRemoteDesktopLaunch(config, { host: 'win.example', protocol: 'rdp' }), /密码/);
  assert.match(createGuacamoleJsonToken(jsonSecret, { username: 'admin', expires: Date.now() + 1000, connections: {} }), /^[A-Za-z0-9+/]+=*$/);
});
