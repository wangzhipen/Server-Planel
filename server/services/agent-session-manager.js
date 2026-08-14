'use strict';

/** Owns strongly bound, short-lived Agent operation sessions. */
const crypto = require('crypto');

function createAgentSessionManager({ now = Date.now } = {}) {
  const sessions = new Map();
  function create(input = {}) {
    const session = {
      sessionId: String(input.sessionId || crypto.randomUUID()),
      agentId: String(input.agentId || ''),
      hostId: String(input.hostId || ''),
      userId: String(input.userId || ''),
      purpose: String(input.purpose || ''),
      resource: input.resource || null,
      createdAt: now(),
    };
    if (!session.agentId || !session.hostId || !session.userId || !session.purpose) throw new Error('Agent session binding is incomplete');
    if (sessions.has(session.sessionId)) throw new Error('Agent session already exists');
    sessions.set(session.sessionId, session);
    return session;
  }
  function get(sessionId) { return sessions.get(String(sessionId || '')) || null; }
  function assert(input = {}) {
    const session = get(input.sessionId);
    const matches = session
      && (!input.agentId || session.agentId === String(input.agentId))
      && (!input.hostId || session.hostId === String(input.hostId))
      && (!input.userId || session.userId === String(input.userId))
      && (!input.purpose || session.purpose === String(input.purpose));
    if (!matches) throw Object.assign(new Error('Agent session binding mismatch'), { code: 'AGENT_SESSION_FORBIDDEN' });
    return session;
  }
  function close(sessionId) { const session = get(sessionId); if (session) sessions.delete(session.sessionId); return session; }
  function detachAgent(agentId) {
    const detached = [];
    for (const session of sessions.values()) if (session.agentId === String(agentId || '')) { sessions.delete(session.sessionId); detached.push(session); }
    return detached;
  }
  function list(filter = {}) { return [...sessions.values()].filter(session => Object.entries(filter).every(([key, value]) => !value || session[key] === String(value))); }
  return { create, get, assert, close, detachAgent, list };
}

module.exports = { createAgentSessionManager };
