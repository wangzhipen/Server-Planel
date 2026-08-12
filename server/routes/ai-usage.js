'use strict';

/** Authenticated aggregate usage summary for the current administrator. */
const express = require('express');
function createAiUsageRouter({ usage }) { const router = express.Router(); router.get('/ai/usage/summary', async (req, res) => { try { const range = String(req.query.range || '24h'); const hours = range === '30d' ? 720 : range === '7d' ? 168 : 24; const summary = await usage.summary(req.user?.username, { from: new Date(Date.now() - hours * 3600e3).toISOString() }); res.json({ success: true, range, summary }); } catch (error) { res.status(400).json({ success: false, message: error.message || 'AI usage unavailable', code: error.code || 'AI_USAGE_FAILED' }); } }); return router; }
module.exports = createAiUsageRouter;
