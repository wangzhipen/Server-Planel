'use strict';

/** Short-lived loopback TCP relay backed by an authenticated Agent channel. */
const crypto = require('crypto');
const net = require('net');

function createAgentTcpRelay({ channels, sessions = null, bindHost = '127.0.0.1', advertiseHost = bindHost, ttlMs = 120000 } = {}) {
  const relays = new Map();
  function close(sessionId) {
    const relay = relays.get(sessionId); if (!relay) return;
    relays.delete(sessionId); clearTimeout(relay.timer);
    sessions?.close(sessionId);
    channels.send(relay.agentId, { type: 'tcp.close', sessionId });
    try { relay.socket?.destroy(); } catch {}
    try { relay.server.close(); } catch {}
  }
  function route(agentId, message) {
    const relay = relays.get(String(message.sessionId || ''));
    if (!relay || relay.agentId !== agentId) return false;
    try { sessions?.assert({ sessionId: message.sessionId, agentId, hostId: relay.hostId, userId: relay.userId, purpose: relay.purpose }); } catch { return false; }
    if (message.type === 'tcp.data' && relay.socket) {
      try { relay.socket.write(Buffer.from(String(message.data || ''), 'base64')); } catch { close(message.sessionId); }
    } else if (message.type === 'tcp.closed' || message.type === 'tcp.error') close(message.sessionId);
    return true;
  }
  function detach(agentId) {
    for (const [sessionId, relay] of relays) if (relay.agentId === String(agentId || '')) close(sessionId);
  }
  function open(context, targetPort) {
    return new Promise((resolve, reject) => {
      const binding = typeof context === 'object' ? context : { agentId: context };
      const agentId = String(binding.agentId || '');
      if (!channels.online(agentId)) return reject(new Error('Agent 运维通道离线'));
      const port = Number(targetPort);
      if (![22, 3389, 5900].includes(port)) return reject(new Error('Agent TCP 目标端口不受支持'));
      const sessionId = crypto.randomUUID();
      const server = net.createServer({ pauseOnConnect: true }, socket => {
        const relay = relays.get(sessionId); if (!relay || relay.socket) return socket.destroy();
        relay.socket = socket;
        socket.on('data', data => channels.send(agentId, { type: 'tcp.data', sessionId, data: data.toString('base64') }));
        socket.on('close', () => close(sessionId)); socket.on('error', () => close(sessionId));
        if (!channels.send(agentId, { type: 'tcp.open', sessionId, port })) return close(sessionId);
        socket.resume();
      });
      server.once('error', reject);
      server.listen(0, bindHost, () => {
        const timer = setTimeout(() => close(sessionId), ttlMs); timer.unref?.();
        const purpose = binding.purpose || (port === 3389 ? 'rdp' : port === 5900 ? 'vnc' : 'tcp');
        relays.set(sessionId, { agentId, hostId: String(binding.hostId || ''), userId: String(binding.userId || ''), purpose, server, socket: null, timer });
        if (sessions) sessions.create({ sessionId, agentId, hostId: binding.hostId, userId: binding.userId, purpose });
        resolve({ host: advertiseHost, port: server.address().port, sessionId, close: () => close(sessionId) });
      });
    });
  }
  return { open, route, close, detach };
}

module.exports = { createAgentTcpRelay };
