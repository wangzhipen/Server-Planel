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

function createSoftwareRouter() {
  const router = express.Router();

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
      const result = await preflightSoftwareBundle(req.body);
      res.json({ success: true, platform: result.platform, steps: result.steps, plan: result.bundlePlan });
    } catch (error) {
      const badRequest = /不支持|无效|缺少|非法|绝对路径|组件版本/.test(error.message);
      res.status(badRequest ? 400 : 502).json({ success: false, message: error.message });
    }
  });

  router.post('/software/preflight', softwareProbeRateLimit, softwareProbeConcurrencyLimit, async (req, res) => {
    try {
      const { platform, plan } = await preflightSoftware(req.body);
      res.json({ success: true, platform, plan: publicPlan(plan) });
    } catch (error) {
      const badRequest = /不支持|无效|缺少|非法|绝对路径/.test(error.message);
      res.status(badRequest ? 400 : 502).json({ success: false, message: error.message, stage: error.stage || 'unknown', exitCode: error.exitCode ?? null });
    }
  });

  router.post('/software/compatibility', softwareProbeRateLimit, softwareProbeConcurrencyLimit, async (req, res) => {
    try {
      const compatibility = await inspectSoftwareCompatibility(req.body);
      res.json({ success: true, ...compatibility });
    } catch (error) {
      const badRequest = /不支持|无效|缺少|非法|绝对路径/.test(error.message);
      res.status(badRequest ? 400 : 502).json({ success: false, message: error.message });
    }
  });

  return router;
}

module.exports = createSoftwareRouter;
