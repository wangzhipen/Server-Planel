'use strict';

/** Authenticated preview endpoint for the bounded AI platform context. */
const express = require('express');
function requestId(req) { return req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}`; }
function errorResponse(req, res, error, fallback = 'AI context unavailable') { const status = error.code === 'HOST_NOT_FOUND' ? 404 : error.code === 'HOST_ACCESS_DENIED' ? 403 : 400; return res.status(status).json({ success: false, message: error.message || fallback, code: error.code || 'AI_CONTEXT_FAILED', requestId: requestId(req) }); }
function createAiContextRouter({ contextService, hostAccessResolver = null, writeAuditEntry = () => {} }) {
  const router = express.Router();
  router.all(['/ai/context/preview', '/ai/context/preview/'], async (req, res) => {
    try { const input = req.method === 'GET' ? req.query : req.body || {}; if (input.hostId && hostAccessResolver) await hostAccessResolver.assertAccess(req.user, String(input.hostId)); const preview = await contextService.buildAssistantContext(input); writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, preview.data.hostId || '-', 'success', { username: req.user?.username, module: 'ai', action: 'context_preview', requestId: requestId(req) }); res.json({ success: true, preview: { ...preview, text: undefined } }); }
    catch (error) { writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, '-', 'failed', { username: req.user?.username, module: 'ai', action: 'context_preview', requestId: requestId(req) }); errorResponse(req, res, error); }
  });
  return router;
}
module.exports = createAiContextRouter;
