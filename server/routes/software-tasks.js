'use strict';

/** Authenticated API for creating, observing, and cancelling durable software deployment tasks. */
const express = require('express');
const { validateInstallRequest } = require('../software/installer');

const FORBIDDEN_KEYS = /^(?:password|private_?key|credential|ticket|token|command|script|shell|bash|powershell|host|address|username|port)$/i;
function badRequest(error) { return /invalid|required|unsupported|does not exist|must|only|Host|software|version|path|option/i.test(String(error.message)); }
function errorStatus(error, fallback = 400) { return error?.code === 'HOST_ACCESS_DENIED' ? 403 : fallback; }
function validateBody(input = {}) {
  if (!input || typeof input !== 'object' || Array.isArray(input)) throw new Error('Software task request is invalid');
  const allowed = new Set(['hostId', 'operation', 'software', 'version', 'options']);
  for (const key of Object.keys(input)) if (!allowed.has(key) || FORBIDDEN_KEYS.test(key)) throw new Error('Software task request contains unsupported fields');
  if (!['install', 'uninstall'].includes(input.operation)) throw new Error('Software task operation is invalid');
  if (!input.options || typeof input.options !== 'object' || Array.isArray(input.options)) throw new Error('Software task options are invalid');
  for (const key of Object.keys(input.options)) if (key !== 'targetDir' || FORBIDDEN_KEYS.test(key)) throw new Error('Software task options are invalid');
  const request = validateInstallRequest({ softwareId: input.software, version: input.version, targetDir: input.options.targetDir });
  return { hostId: String(input.hostId || ''), operation: input.operation, software: request.softwareId, version: request.version, options: { targetDir: request.targetDir } };
}

function createSoftwareTaskRouter({ tasks, hosts, settings, worker, writeAuditEntry, store = null, hostAccessResolver = null }) {
  const router = express.Router();
  const allowedHostIds = async req => hostAccessResolver && req.user?.role !== 'admin' ? (await hostAccessResolver.listAccessible(req.user)).map(host => host.id) : null;
  const assertHost = (req, hostId) => hostAccessResolver ? hostAccessResolver.assertAccess(req.user, hostId) : hosts.get(hostId);
  const assertTask = async (req, task) => { if (task?.hostId) await assertHost(req, task.hostId); return task; };
  const audit = (req, action, result, task = null, details = {}) => {
    req.auditRecorded = true;
    writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, task ? `${task.operation}:${task.software}@${task.version}` : details.hostId || '-', result, { username: req.user?.username, userId: req.user?.username, method: req.method, path: req.path, module: 'software', action, hostId: task?.hostId || details.hostId, details: { taskId: task?.id || details.taskId || '' } });
  };
  const timeout = async () => {
    const row = await settings.get('software.taskTimeoutSeconds'); const number = Number(row?.value);
    return Number.isInteger(number) && number >= 60 && number <= 7200 ? number : 1800;
  };
  router.post('/software/tasks', async (req, res) => {
    try {
      const input = validateBody(req.body); await assertHost(req, input.hostId); const timeoutSeconds = await timeout();
      const createTask = async tx => {
        const host = tx ? await hosts.get(input.hostId, tx) : await hosts.get(input.hostId);
        if (!host || !host.enabled || host.os !== 'linux') throw new Error('Target Host is unavailable or is not Linux');
        return tasks.create({ ...input, hostName: host.name, hostAddress: host.address, createdByUserId: req.user?.username, createdByUsername: req.user?.username, timeoutSeconds }, tx);
      };
      const task = store?.transaction ? await store.transaction(createTask) : await createTask(null);
      audit(req, 'task_create', 'success', task); res.status(201).json({ success: true, task });
      worker?.runOnce().catch(() => {});
    } catch (error) { audit(req, 'task_create', 'failed', null, { hostId: req.body?.hostId }); res.status(errorStatus(error, badRequest(error) ? 400 : 500)).json({ success: false, message: error.message, code: error.code || 'SOFTWARE_TASK_CREATE_FAILED' }); }
  });
  router.get('/software/tasks', async (req, res) => {
    try {
      const result = await tasks.list({ status: req.query.status, hostId: req.query.hostId, hostIds: await allowedHostIds(req), limit: req.query.limit, offset: req.query.offset });
      res.json({ success: true, ...result });
    } catch (error) { res.status(errorStatus(error)).json({ success: false, message: error.message, code: error.code || 'SOFTWARE_TASK_LIST_FAILED' }); }
  });
  router.get('/software/tasks/:id', async (req, res) => {
    try { const task = await tasks.get(req.params.id); if (!task) return res.status(404).json({ success: false, message: 'Software task does not exist', code: 'TASK_NOT_FOUND' }); await assertTask(req, task); res.json({ success: true, task, events: await tasks.events(task.id) }); }
    catch (error) { res.status(errorStatus(error)).json({ success: false, message: error.message, code: error.code || 'SOFTWARE_TASK_READ_FAILED' }); }
  });
  router.get('/software/tasks/:id/logs', async (req, res) => {
    try { const task = await tasks.get(req.params.id); if (!task) return res.status(404).json({ success: false, message: 'Software task does not exist', code: 'TASK_NOT_FOUND' }); await assertTask(req, task); res.json({ success: true, ...(await tasks.logs(req.params.id, { afterSequence: req.query.afterSequence, limit: req.query.limit })) }); }
    catch (error) { res.status(errorStatus(error, error.code === 'TASK_NOT_FOUND' ? 404 : 400)).json({ success: false, message: error.message, code: error.code || 'SOFTWARE_TASK_LOGS_FAILED' }); }
  });
  router.post('/software/tasks/:id/cancel', async (req, res) => {
    try { const task = await tasks.get(req.params.id); if (!task) return res.status(404).json({ success: false, message: 'Software task does not exist', code: 'TASK_NOT_FOUND' }); await assertTask(req, task); const result = await tasks.requestCancel(req.params.id); if (result.running) worker?.cancel(result.task.id); audit(req, 'task_cancel', 'success', result.task); res.json({ success: true, task: result.task, message: result.running ? '已请求取消，正在尝试终止远程命令' : '任务已取消' }); }
    catch (error) { audit(req, 'task_cancel', 'failed', null, { taskId: req.params.id }); res.status(errorStatus(error, error.code === 'TASK_NOT_FOUND' ? 404 : 409)).json({ success: false, message: error.message, code: error.code || 'SOFTWARE_TASK_CANCEL_FAILED' }); }
  });
  return router;
}

module.exports = createSoftwareTaskRouter;
