'use strict';

/** Authenticated provider capability and one-shot connection test API. */
const express = require('express');
function requestId(req) { return req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}`; }
function createAiProviderRouter({ registry, settings = null, store = null, writeAuditEntry = () => {} }) {
  const router = express.Router();
  const CONFIG_KEY = 'ai.config';
  async function readConfig() {
    const row = await settings?.get(CONFIG_KEY);
    if (!row) return null;
    try { const value = JSON.parse(row.value); return value && typeof value === 'object' ? value : null; } catch { return null; }
  }
  router.get('/ai/providers', (_req, res) => res.json({ success: true, providers: registry.listProviders() }));
  router.get('/ai/config', async (_req, res) => {
    try { return res.json({ success: true, config: await readConfig() }); }
    catch (error) { return res.status(503).json({ success: false, code: 'AI_CONFIG_UNAVAILABLE', message: error.message }); }
  });
  router.put('/ai/config', async (req, res) => {
    try {
      if (!settings || !store) throw Object.assign(new Error('AI config storage is unavailable'), { code: 'AI_CONFIG_UNAVAILABLE' });
      const profile = registry.normalizeProfile(req.body || {});
      const config = { providerId: String(req.body?.providerId || req.body?.type || profile.type).slice(0, 80), providerName: profile.name, baseUrl: profile.baseUrl, model: profile.model, capabilities: profile.capabilities, updatedAt: new Date().toISOString() };
      await store.transaction(async tx => settings.set(CONFIG_KEY, JSON.stringify(config), tx));
      writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, config.providerId, 'success', { username: req.user?.username, module: 'ai', action: 'config.update' });
      return res.json({ success: true, config });
    } catch (error) { writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, 'ai.config', 'failed', { username: req.user?.username, module: 'ai', action: 'config.update', reason: error.code || error.message }); return res.status(error.code === 'AI_CONFIG_UNAVAILABLE' ? 503 : 400).json({ success: false, code: error.code || 'AI_CONFIG_INVALID', message: error.message }); }
  });
  router.post('/ai/providers/test', async (req, res) => {
    try { const result = await registry.testConnection(req.body || {}); writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, req.body?.model || '-', 'success', { username: req.user?.username, module: 'ai', action: 'provider_test', requestId: requestId(req) }); res.json({ success: true, ...result }); }
    catch (error) { writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, req.body?.model || '-', 'failed', { username: req.user?.username, module: 'ai', action: 'provider_test', requestId: requestId(req), reason: error.code || error.message }); res.status(502).json({ success: false, message: error.message || 'Provider test failed', code: error.code || 'AI_PROVIDER_TEST_FAILED', requestId: requestId(req) }); }
  });
  return router;
}
module.exports = createAiProviderRouter;
