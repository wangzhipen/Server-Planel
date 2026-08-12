'use strict';

/** Authenticated provider capability and one-shot connection test API. */
const express = require('express');
function requestId(req) { return req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}`; }
function createAiProviderRouter({ registry, writeAuditEntry = () => {} }) {
  const router = express.Router();
  router.get('/ai/providers', (_req, res) => res.json({ success: true, providers: registry.listProviders() }));
  router.post('/ai/providers/test', async (req, res) => {
    try { const result = await registry.testConnection(req.body || {}); writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, req.body?.model || '-', 'success', { username: req.user?.username, module: 'ai', action: 'provider_test', requestId: requestId(req) }); res.json({ success: true, ...result }); }
    catch (error) { writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, req.body?.model || '-', 'failed', { username: req.user?.username, module: 'ai', action: 'provider_test', requestId: requestId(req), reason: error.code || error.message }); res.status(502).json({ success: false, message: error.message || 'Provider test failed', code: error.code || 'AI_PROVIDER_TEST_FAILED', requestId: requestId(req) }); }
  });
  return router;
}
module.exports = createAiProviderRouter;
