'use strict';

/** Authenticated AI conversation and message history API with user isolation. */
const express = require('express');
function requestId(req) { return req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}`; }
function sendError(req, res, status, error, code = 'AI_CONVERSATION_FAILED') { return res.status(status).json({ success: false, message: error.message || 'AI conversation request failed', code: error.code || code, requestId: requestId(req) }); }
function createAiConversationRouter({ conversations, writeAuditEntry = () => {} }) {
  const router = express.Router(); const userId = req => String(req.user?.username || ''); const audit = (req, action, result, target = '-') => writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, target, result, { username: req.user?.username, userId: userId(req), module: 'ai', action, requestId: requestId(req) });
  router.get('/ai/conversations', async (req, res) => { try { const result = await conversations.list(userId(req), req.query); audit(req, 'conversation.list', 'success'); res.json({ success: true, ...result }); } catch (error) { audit(req, 'conversation.list', 'failed'); sendError(req, res, 400, error); } });
  router.post('/ai/conversations', async (req, res) => { try { const conversation = await conversations.create({ ...req.body, createdByUserId: userId(req), createdByUsername: req.user?.username }); audit(req, 'conversation.create', 'success', conversation.id); res.status(201).json({ success: true, conversation }); } catch (error) { audit(req, 'conversation.create', 'failed'); sendError(req, res, 400, error); } });
  router.get('/ai/conversations/:id', async (req, res) => { try { const result = await conversations.messages(req.params.id, userId(req), req.query); audit(req, 'conversation.read', 'success', req.params.id); res.json({ success: true, ...result }); } catch (error) { audit(req, 'conversation.read', 'failed', req.params.id); sendError(req, res, error.code === 'AI_CONVERSATION_NOT_FOUND' ? 404 : 400, error); } });
  router.patch('/ai/conversations/:id', async (req, res) => { try { const conversation = await conversations.update(req.params.id, userId(req), req.body || {}); audit(req, 'conversation.rename', 'success', req.params.id); res.json({ success: true, conversation }); } catch (error) { audit(req, 'conversation.rename', 'failed', req.params.id); sendError(req, res, error.code === 'AI_CONVERSATION_NOT_FOUND' ? 404 : 400, error); } });
  router.delete('/ai/conversations/:id', async (req, res) => { try { const conversation = await conversations.remove(req.params.id, userId(req)); audit(req, 'conversation.delete', 'success', req.params.id); res.json({ success: true, conversation }); } catch (error) { audit(req, 'conversation.delete', 'failed', req.params.id); sendError(req, res, error.code === 'AI_CONVERSATION_NOT_FOUND' ? 404 : 400, error); } });
  return router;
}
module.exports = createAiConversationRouter;
