'use strict';

/** Authenticated Host-ID-only API for restricted operations and service management. */
const express = require('express');
const { validateServiceName, validatePid } = require('../services/host-operations-service');

const FORBIDDEN_BODY_KEYS = /^(?:host|address|port|username|password|private_?key|credential|ticket|command|script|shell|bash|powershell)$/i;
function apiError(req, res, error) { const status = error.status || (error.code === 'HOST_NOT_FOUND' ? 404 : error.code === 'HOST_DISABLED' ? 409 : 400); return res.status(status).json({ success: false, code: error.code || 'HOST_OPERATION_FAILED', message: error.message || '主机操作失败', requestId: req.get('X-Request-Id') || `req_${Date.now()}_${Math.random().toString(36).slice(2)}` }); }
function rejectBody(input) { if (!input || typeof input !== 'object' || Array.isArray(input)) throw Object.assign(new Error('请求体格式无效'), { code: 'HOST_OPERATION_INVALID_REQUEST' }); for (const key of Object.keys(input)) if (FORBIDDEN_BODY_KEYS.test(key)) throw Object.assign(new Error('请求包含不支持的字段'), { code: 'HOST_OPERATION_INVALID_REQUEST' }); }
function rejectQuery(input = {}) { for (const key of Object.keys(input)) if (FORBIDDEN_BODY_KEYS.test(key)) throw Object.assign(new Error('请求包含不支持的字段'), { code: 'HOST_OPERATION_INVALID_REQUEST' }); }
function createHostOperationsRouter({ hosts, resolveHostConnection, operations, writeAuditEntry = () => {} }) {
  const router = express.Router();
  const audit = (req, action, result, hostId, target) => { req.auditRecorded = true; writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, target || hostId || '-', result, { username: req.user?.username, userId: req.user?.username, method: req.method, path: req.path, module: 'host-operations', action, hostId, requestId: req.get('X-Request-Id') || '' }); };
  const connection = async req => { const hostId = String(req.params.hostId || ''); const host = await hosts.get(hostId); if (!host) throw Object.assign(new Error('主机不存在'), { code: 'HOST_NOT_FOUND', status: 404 }); if (!host.enabled) throw Object.assign(new Error('主机已禁用'), { code: 'HOST_DISABLED', status: 409 }); return resolveHostConnection(host.id, 'host-operations'); };
  const read = (action, method) => async (req, res) => { try { rejectQuery(req.query); const item = await method(await connection(req), req); res.json({ success: true, hostId: req.params.hostId, ...(Array.isArray(item) ? { [action]: item } : action === 'overview' ? { overview: item } : item) }); } catch (error) { apiError(req, res, error); } };
  router.get('/hosts/:hostId/operations/overview', read('overview', connectionData => operations.overview(connectionData)));
  router.get('/hosts/:hostId/services', read('services', connectionData => operations.services(connectionData)));
  router.get('/hosts/:hostId/services/:serviceName', read('service', (connectionData, req) => operations.serviceDetail(connectionData, validateServiceName(req.params.serviceName))));
  router.get('/hosts/:hostId/services/:serviceName/logs', read('logs', (connectionData, req) => operations.serviceLogs(connectionData, validateServiceName(req.params.serviceName), req.query.lines)));
  router.get('/hosts/:hostId/processes', read('processes', (connectionData, req) => operations.processes(connectionData, { sort: req.query.sort, limit: req.query.limit, search: req.query.search })));
  router.get('/hosts/:hostId/ports', read('ports', (connectionData, req) => operations.ports(connectionData, req.query.view)));
  for (const action of ['start', 'stop', 'restart', 'reload']) router.post(`/hosts/:hostId/services/:serviceName/${action}`, async (req, res) => { const hostId = String(req.params.hostId || ''); const target = String(req.params.serviceName || ''); try { rejectBody(req.body); const result = await operations.serviceAction(await connection(req), validateServiceName(target), action); audit(req, `service_${action}`, 'success', hostId, target); res.json({ success: true, hostId, service: result }); } catch (error) { audit(req, `service_${action}`, 'failed', hostId, target); apiError(req, res, error); } });
  router.post('/hosts/:hostId/processes/:pid/terminate', async (req, res) => { const hostId = String(req.params.hostId || ''); const target = String(req.params.pid || ''); try { rejectBody(req.body); const result = await operations.terminateProcess(await connection(req), validatePid(target)); audit(req, 'process_terminate', 'success', hostId, `pid:${target}`); res.json({ success: true, hostId, process: result }); } catch (error) { audit(req, 'process_terminate', 'failed', hostId, `pid:${target}`); apiError(req, res, error); } });
  return router;
}
module.exports = createHostOperationsRouter;
