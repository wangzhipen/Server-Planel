'use strict';

const express = require('express');
const { listSoftware } = require('../software/catalog');
const { preflightSoftware } = require('../software/preflight');
const { inspectSoftwareCompatibility } = require('../software/compatibility');
const { softwareProbeRateLimit, softwareProbeConcurrencyLimit } = require('../middleware/rateLimit');
const { listBundles, buildBundlePlan } = require('../software/bundles');
const { preflightSoftwareBundle } = require('../software/bundle-install');

function publicPlan(plan) {
  const { script, ...safePlan } = plan;
  return safePlan;
}

function softwareErrorStatus(error, badRequestPattern) {
  if (error.code === 'SOFTWARE_TICKET_REQUIRED' || /ticket/i.test(error.message)) return 403;
  return badRequestPattern.test(error.message) ? 400 : 502;
}

function createSoftwareRouter({ getVerifiedConnection } = {}) {
  const router = express.Router();
  const resolve = (req) => {
    const body = req.body || {};
    if (!body.hostId) throw new Error('Host ID is required');
    if (typeof getVerifiedConnection !== 'function') throw new Error('Host connection is unavailable');
    const ticket = String(req.get('X-Connection-Ticket') || '');
    if (!ticket) { const error = new Error('Software connection ticket is required'); error.code = 'SOFTWARE_TICKET_REQUIRED'; throw error; }
    const connection = getVerifiedConnection(req.user, ticket, { hostId: body.hostId, purpose: 'software' }, 'ssh');
    return { ...body, ...connection };
  };

  router.get('/software/catalog', (req, res) => {
    res.json({ success: true, updatedAt: '2026-08-09', catalog: listSoftware() });
  });

  router.get('/software/bundles', (_req, res) => res.json({ success: true, bundles: listBundles() }));

  router.post('/software/bundles/plan', (req, res) => {
    try { res.json({ success: true, plan: buildBundlePlan(req.body) }); }
    catch (error) { res.status(400).json({ success: false, message: error.message }); }
  });

  router.post('/software/bundles/preflight', softwareProbeRateLimit, softwareProbeConcurrencyLimit, async (req, res) => {
    try {
      const result = await preflightSoftwareBundle(resolve(req));
      res.json({ success: true, platform: result.platform, steps: result.steps, plan: result.bundlePlan });
    } catch (error) {
      res.status(softwareErrorStatus(error, /不支持|无效|缺少|非法|绝对路径|组件版本/)).json({ success: false, message: error.message });
    }
  });

  router.post('/software/preflight', softwareProbeRateLimit, softwareProbeConcurrencyLimit, async (req, res) => {
    try {
      const { platform, plan } = await preflightSoftware(resolve(req));
      res.json({ success: true, platform, plan: publicPlan(plan) });
    } catch (error) {
      res.status(softwareErrorStatus(error, /不支持|无效|缺少|非法|绝对路径/)).json({ success: false, message: error.message, stage: error.stage || 'unknown', exitCode: error.exitCode ?? null });
    }
  });

  router.post('/software/compatibility', softwareProbeRateLimit, softwareProbeConcurrencyLimit, async (req, res) => {
    try {
      const compatibility = await inspectSoftwareCompatibility(resolve(req));
      res.json({ success: true, ...compatibility });
    } catch (error) {
      res.status(softwareErrorStatus(error, /不支持|无效|缺少|非法|绝对路径/)).json({ success: false, message: error.message });
    }
  });

  return router;
}

module.exports = createSoftwareRouter;
