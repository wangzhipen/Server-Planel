'use strict';

/** Single Host authorization boundary shared by HTTP and WebSocket operations. */
function createHostAccessResolver({ hosts, access }) {
  if (!hosts || !access) throw new Error('Host and user access services are required');
  async function listAccessible(identity) {
    const rows = await hosts.list();
    if (access.isAdmin(identity)) return rows;
    const allowed = new Set(await access.hostIds(identity));
    return rows.filter(host => allowed.has(String(host.id)));
  }
  async function canAccess(identity, hostId) {
    if (!identity || !hostId) return false;
    if (access.isAdmin(identity)) return Boolean(await hosts.get(hostId));
    return (await access.hostIds(identity)).includes(String(hostId)) && Boolean(await hosts.get(hostId));
  }
  async function assertAccess(identity, hostId) {
    if (await canAccess(identity, hostId)) return hosts.get(hostId);
    const error = new Error('当前账号无权访问该服务器'); error.code = 'HOST_ACCESS_DENIED'; error.status = 403; throw error;
  }
  return { listAccessible, canAccess, assertAccess };
}

function decodePathHostId(value) {
  try { return decodeURIComponent(value); } catch { return ''; }
}
function requestHostIds(req) {
  const match = String(req.path || req.url || '').match(/^\/hosts\/([^/?]+)/);
  const pathId = match && match[1] !== 'test-connection' ? decodePathHostId(match[1]) : '';
  const candidates = [pathId, req.body?.hostId, req.query?.hostId, req.get?.('X-Host-Id')];
  if (Array.isArray(req.body?.hostIds)) candidates.push(...req.body.hostIds);
  return [...new Set(candidates.map(value => String(value || '').trim()).filter(Boolean))];
}
function requestHostId(req) { return requestHostIds(req)[0] || ''; }
function createHostAccessMiddleware(getResolver) {
  return async (req, res, next) => {
    const hostIds = requestHostIds(req); if (!hostIds.length) return next();
    try {
      const resolver = getResolver();
      if (resolver) await Promise.all(hostIds.map(hostId => resolver.assertAccess(req.user, hostId)));
      req.authorizedHostId = hostIds[0]; req.authorizedHostIds = hostIds;
      return next();
    }
    catch (error) { return res.status(error.status || 403).json({ success: false, message: error.message || '当前账号无权访问该服务器', code: error.code || 'HOST_ACCESS_DENIED' }); }
  };
}

module.exports = { createHostAccessResolver, createHostAccessMiddleware, requestHostId, requestHostIds };
