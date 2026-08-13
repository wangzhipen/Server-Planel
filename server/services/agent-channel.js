'use strict';

/** In-memory authenticated reverse channel between an Agent and the panel. */
function createAgentChannelRegistry() {
  const channels = new Map();
  function attach(agentId, ws) {
    const id = String(agentId || '');
    if (!id) throw new Error('Agent ID is required');
    const previous = channels.get(id);
    if (previous && previous !== ws) { try { previous.close(4000, 'Agent reconnected'); } catch {} }
    channels.set(id, ws);
    const cleanup = () => { if (channels.get(id) === ws) channels.delete(id); };
    ws.once('close', cleanup); ws.once('error', cleanup);
    return cleanup;
  }
  function get(agentId) { return channels.get(String(agentId || '')) || null; }
  function send(agentId, message) {
    const ws = get(agentId);
    if (!ws || ws.readyState !== 1) return false;
    ws.send(JSON.stringify(message)); return true;
  }
  function detach(agentId, ws) { if (channels.get(String(agentId || '')) === ws) channels.delete(String(agentId || '')); }
  function online(agentId) { const ws = get(agentId); return Boolean(ws && ws.readyState === 1); }
  function list() { return [...channels.keys()]; }
  return { attach, get, send, detach, online, list };
}

module.exports = { createAgentChannelRegistry };
