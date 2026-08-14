'use strict';

/** One-time Agent registration and authenticated heartbeat/metric ingestion API. */
const express = require('express');
const fs = require('fs');
const path = require('path');
const { buildAgentInstallScript, buildWindowsAgentInstallScript } = require('../agent-installer');

function agentToken(req) { return String(req.get('Authorization') || '').replace(/^Agent\s+/i, '').trim(); }
function failure(res, status, code, message) { return res.status(status).json({ success: false, code, message }); }
function identity(input = {}, ipAddress = '') { return { hostname: String(input.hostname || '').slice(0, 255), ipAddress: String(ipAddress || '').replace(/^::ffff:/, '').slice(0, 128), os: String(input.os || '').slice(0, 128), architecture: String(input.architecture || '').slice(0, 128) }; }
function metricSample(input = {}) {
  if (!input || typeof input !== 'object' || Array.isArray(input)) throw new Error('Agent metrics are invalid');
  return { ...input, collectorType: 'agent', collectedAt: input.collectedAt || new Date().toISOString() };
}

function createAgentRouter({ agents, hosts, monitoring, writeAuditEntry = () => {} }) {
  const router = express.Router();
  const audit = (req, action, result, agentId, details = {}) => writeAuditEntry(req.ip, `API ${req.method} ${req.path}`, agentId || '-', result, {
    username: req.user?.username || '', userId: req.user?.username || '', method: req.method, path: req.path,
    module: 'agent', action, agentId: agentId || '', details,
  });
  router.get('/agents/install.sh', (_req, res) => {
    res.type('text/x-shellscript; charset=utf-8');
    res.set('Cache-Control', 'no-store');
    res.send(buildAgentInstallScript());
  });
  router.get('/agents/install.ps1', (_req, res) => {
    res.type('text/plain; charset=utf-8');
    res.set('Cache-Control', 'no-store');
    res.send(buildWindowsAgentInstallScript());
  });
  router.get('/agents/runtime.py', (_req, res) => {
    res.type('text/x-python; charset=utf-8');
    res.set('Cache-Control', 'no-store');
    res.send(fs.readFileSync(path.join(__dirname, '..', 'agent-runtime.py'), 'utf8').replace(/\r\n/g, '\n'));
  });
  router.post('/agents/register', async (req, res) => {
    const agentId = String(req.body?.agentId || '').slice(0, 128);
    try {
      const result = await agents.register({ agentId, registrationToken: String(req.body?.registrationToken || ''), version: req.body?.version, identity: identity(req.body?.identity, req.ip) });
      audit(req, 'agent.register', 'success', result.agentId, { version: String(req.body?.version || '').slice(0, 128) });
      res.status(201).json({ success: true, agentId: result.agentId, hostId: result.hostId, agentToken: result.agentToken });
    } catch (error) { audit(req, 'agent.register', 'failed', agentId, { reason: error.code || 'AGENT_REGISTRATION_FAILED' }); failure(res, 401, error.code || 'AGENT_REGISTRATION_FAILED', 'Agent registration failed'); }
  });
  router.post('/agents/:agentId/heartbeat', async (req, res) => {
    const agentId = String(req.params.agentId || '');
    try {
      const agent = await agents.authenticate(agentId, agentToken(req));
      const host = await hosts.get(agent.hostId);
      if (!host || !host.enabled || host.connectionMode !== 'agent') { audit(req, 'agent.heartbeat', 'failed', agentId, { reason: 'AGENT_HOST_UNAVAILABLE' }); return failure(res, 409, 'AGENT_HOST_UNAVAILABLE', 'Agent Host is unavailable'); }
      const status = await agents.heartbeat(agentId, { version: req.body?.version, identity: identity(req.body?.identity, req.ip), metrics: req.body?.metrics });
      if (req.body?.metrics) await monitoring.insertSample(host.id, metricSample(req.body.metrics));
      audit(req, 'agent.heartbeat', 'success', agentId, { hostId: host.id, metricsAccepted: Boolean(req.body?.metrics) });
      res.json({ success: true, agent: status, metricsAccepted: Boolean(req.body?.metrics) });
    } catch (error) { audit(req, 'agent.heartbeat', 'failed', agentId, { reason: error.code || 'AGENT_HEARTBEAT_FAILED' }); failure(res, error.code === 'AGENT_UNAUTHORIZED' ? 401 : 400, error.code || 'AGENT_HEARTBEAT_FAILED', error.code === 'AGENT_UNAUTHORIZED' ? 'Agent credential is invalid' : error.message); }
  });
  return router;
}

module.exports = createAgentRouter;
