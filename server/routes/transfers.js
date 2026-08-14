'use strict';

/** Authenticated REST API for durable transfer task creation, history, detail, cancellation, and recovery. */
const express = require('express');
const { assertTransferTaskOwner } = require('../services/transfer-access');

const ALLOWED_TYPES = new Set(['local_upload', 'sftp_upload', 'oss_upload']);
const FORBIDDEN = /password|private.?key|credential|ticket|token|secret|access.?key|authorization/i;
function invalid(error) { return /invalid|required|unsupported|must|Host|path|metadata|type|size/i.test(String(error.message)); }
function requestId(req) { return req.get?.('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}`; }
function publicTask(task) { if (!task) return task; const safe = { ...task }; if (safe.metadata) { safe.metadata = { ...safe.metadata }; delete safe.metadata.localPath; } return safe; }
function errorResponse(req, res, status, message, code) { return res.status(status).json({ success: false, message, code, requestId: requestId(req) }); }
function validateCreate(body = {}) {
  if (!body || typeof body !== 'object' || Array.isArray(body)) throw new Error('Transfer task request is invalid');
  const allowed = new Set(['type', 'hostId', 'sourceName', 'destinationPath', 'fileName', 'totalBytes', 'checksumExpected', 'metadata']);
  for (const key of Object.keys(body)) if (!allowed.has(key) || FORBIDDEN.test(key)) throw new Error('Transfer task request contains unsupported fields');
  const type = String(body.type || ''); if (!ALLOWED_TYPES.has(type)) throw new Error('Transfer type is invalid');
  if (type === 'sftp_upload') throw Object.assign(new Error('SFTP transfer must be created through the verified upload ticket'), { code: 'TRANSFER_SFTP_TICKET_REQUIRED' });
  const totalBytes = Number(body.totalBytes); if (!Number.isInteger(totalBytes) || totalBytes < 0 || totalBytes > 5 * 1024 * 1024 * 1024) throw new Error('Transfer size is invalid');
  const hostId = String(body.hostId || '').trim(); if (type === 'sftp_upload' && !hostId) throw new Error('SFTP transfer requires a Host ID');
  const metadata = body.metadata && typeof body.metadata === 'object' && !Array.isArray(body.metadata) ? body.metadata : {};
  if (FORBIDDEN.test(JSON.stringify(metadata)) || Object.keys(metadata).some(key => /path|file/i.test(key))) throw new Error('Transfer metadata is invalid');
  return { type, hostId, sourceName: String(body.sourceName || body.fileName || '').trim(), destinationPath: String(body.destinationPath || '').trim(), fileName: String(body.fileName || '').trim(), totalBytes, checksumExpected: String(body.checksumExpected || '').trim(), metadata };
}

function createTransferRouter({ transfers, hosts, writeAuditEntry, getCoordinator = () => null, hostAccessResolver = null }) {
  const router = express.Router();
  const allowedHostIds = async req => hostAccessResolver && req.user?.role !== 'admin' ? (await hostAccessResolver.listAccessible(req.user)).map(host => host.id) : null;
  const assertTask = async (req, task) => {
    if (task?.hostId && hostAccessResolver) await hostAccessResolver.assertAccess(req.user, task.hostId);
    else if (!task?.hostId) assertTransferTaskOwner(req.user, task);
    return task;
  };
  const audit = (req, action, result, task, details = {}) => { req.auditRecorded = true; writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, task?.fileName || details.taskId || '-', result, { requestId: requestId(req), username: req.user?.username, userId: req.user?.id || '', method: req.method, path: req.path, module: 'transfer', action, hostId: task?.hostId || details.hostId || '', details: { taskId: task?.id || details.taskId || '' } }); };
  router.post('/transfers', async (req, res) => {
    try {
      const input = validateCreate(req.body);
      if (input.hostId && hostAccessResolver) await hostAccessResolver.assertAccess(req.user, input.hostId);
      if (input.type === 'sftp_upload') { const host = await hosts.get(input.hostId); if (!host || !host.enabled || host.os !== 'linux') throw new Error('Target Host is unavailable for SFTP transfer'); }
      const task = await transfers.create({ ...input, direction: 'upload', sourceType: 'browser', destinationType: input.type === 'oss_upload' ? 'oss' : 'panel_storage', resumeSupported: input.type !== 'oss_upload', createdByUserId: req.user?.id || null, createdByUsername: req.user?.username });
      audit(req, 'transfer_create', 'success', task); res.status(201).json({ success: true, task: publicTask(task) });
    } catch (error) { audit(req, 'transfer_create', 'failed', null, { hostId: req.body?.hostId }); return errorResponse(req, res, invalid(error) ? 400 : 500, error.message, error.code || 'TRANSFER_CREATE_FAILED'); }
  });
  router.get('/transfers', async (req, res) => { try { const result = await transfers.list({ ...req.query, hostIds: await allowedHostIds(req), createdByUserId: req.user?.id || req.user?.username }); res.json({ success: true, ...result, tasks: result.tasks.map(publicTask) }); } catch (error) { return errorResponse(req, res, error.code === 'HOST_ACCESS_DENIED' ? 403 : 400, error.message, error.code || 'TRANSFER_LIST_FAILED'); } });
  router.get('/transfers/:id', async (req, res) => { try { const task = await transfers.get(req.params.id); if (!task) return errorResponse(req, res, 404, 'Transfer task does not exist', 'TRANSFER_NOT_FOUND'); await assertTask(req, task); res.json({ success: true, task: publicTask(task), events: await transfers.events(task.id), chunks: task.resumeSupported ? await transfers.chunks(task.id) : [] }); } catch (error) { return errorResponse(req, res, error.code === 'HOST_ACCESS_DENIED' ? 403 : 400, error.message, error.code || 'TRANSFER_READ_FAILED'); } });
  router.post('/transfers/:id/cancel', async (req, res) => { try { const task = await transfers.get(req.params.id); if (!task) return errorResponse(req, res, 404, 'Transfer task does not exist', 'TRANSFER_NOT_FOUND'); await assertTask(req, task); const result = await transfers.requestCancel(req.params.id); if (result.running) getCoordinator()?.cancel(req.params.id); audit(req, 'transfer_cancel', 'success', result.task); res.json({ success: true, task: publicTask(result.task), running: result.running }); } catch (error) { audit(req, 'transfer_cancel', 'failed', null, { taskId: req.params.id }); return errorResponse(req, res, error.code === 'HOST_ACCESS_DENIED' ? 403 : error.code === 'TRANSFER_NOT_FOUND' ? 404 : 409, error.message, error.code || 'TRANSFER_CANCEL_FAILED'); } });
  router.post('/transfers/:id/resume', async (req, res) => { try { const task = await transfers.get(req.params.id); if (!task) throw Object.assign(new Error('Transfer task does not exist'), { code: 'TRANSFER_NOT_FOUND' }); await assertTask(req, task); if (!task.resumeSupported || task.status !== 'interrupted') throw Object.assign(new Error('Transfer task cannot be resumed'), { code: 'TRANSFER_RESUME_UNSUPPORTED' }); let resumed; if (task.type === 'sftp_upload') { const coordinator = getCoordinator(); if (!coordinator) throw Object.assign(new Error('SFTP transfer coordinator is unavailable'), { code: 'TRANSFER_COORDINATOR_UNAVAILABLE' }); resumed = await transfers.requeue(task.id); Promise.resolve(coordinator.runSftp(task.id)).catch(() => {}); } else resumed = await transfers.requeue(task.id); audit(req, 'transfer_resume', 'success', resumed); res.json({ success: true, task: publicTask(resumed) }); } catch (error) { audit(req, 'transfer_resume', 'failed', null, { taskId: req.params.id }); return errorResponse(req, res, error.code === 'HOST_ACCESS_DENIED' ? 403 : error.code === 'TRANSFER_NOT_FOUND' ? 404 : 409, error.message, error.code || 'TRANSFER_RESUME_FAILED'); } });
  router.patch('/transfers/:id/progress', async (req, res) => { try { let task = await transfers.get(req.params.id); if (!task) throw Object.assign(new Error('Transfer task does not exist'), { code: 'TRANSFER_NOT_FOUND' }); await assertTask(req, task); if (task.type !== 'oss_upload') throw Object.assign(new Error('Only browser-direct OSS tasks may report browser progress'), { code: 'TRANSFER_PROGRESS_FORBIDDEN' }); if (task.status === 'pending') task = await transfers.start(task.id, String(req.body?.phase || 'uploading')); const updated = await transfers.updateProgress(task.id, { transferredBytes: req.body?.transferredBytes, phase: req.body?.phase || 'uploading' }); res.json({ success: true, task: publicTask(updated) }); } catch (error) { return errorResponse(req, res, error.code === 'HOST_ACCESS_DENIED' ? 403 : error.code === 'TRANSFER_NOT_FOUND' ? 404 : 409, error.message, error.code || 'TRANSFER_PROGRESS_FAILED'); } });
  router.post('/transfers/:id/complete', async (req, res) => { try { const task = await transfers.get(req.params.id); if (!task) throw Object.assign(new Error('Transfer task does not exist'), { code: 'TRANSFER_NOT_FOUND' }); await assertTask(req, task); if (!['oss_upload', 'local_upload'].includes(task.type)) throw Object.assign(new Error('This transfer type cannot be completed by the browser'), { code: 'TRANSFER_COMPLETE_FORBIDDEN' }); const status = ['success', 'failed', 'cancelled'].includes(req.body?.status) ? req.body.status : 'failed'; const finished = await transfers.finish(task.id, { status, transferredBytes: req.body?.transferredBytes, errorCode: req.body?.errorCode, errorMessage: req.body?.errorMessage }); res.json({ success: true, task: publicTask(finished) }); } catch (error) { return errorResponse(req, res, error.code === 'HOST_ACCESS_DENIED' ? 403 : error.code === 'TRANSFER_NOT_FOUND' ? 404 : 409, error.message, error.code || 'TRANSFER_COMPLETE_FAILED'); } });
  return router;
}

module.exports = createTransferRouter;
