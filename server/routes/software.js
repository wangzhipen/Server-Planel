'use strict';

const express = require('express');
const { listSoftware } = require('../software/catalog');
const { preflightSoftware } = require('../software/preflight');

function publicPlan(plan) {
  const { script, ...safePlan } = plan;
  return safePlan;
}

function createSoftwareRouter() {
  const router = express.Router();

  router.get('/software/catalog', (req, res) => {
    res.json({ success: true, updatedAt: '2026-08-09', catalog: listSoftware() });
  });

  router.post('/software/preflight', async (req, res) => {
    try {
      const { platform, plan } = await preflightSoftware(req.body);
      res.json({ success: true, platform, plan: publicPlan(plan) });
    } catch (error) {
      const badRequest = /不支持|无效|缺少|非法|绝对路径/.test(error.message);
      res.status(badRequest ? 400 : 502).json({ success: false, message: error.message, stage: error.stage || 'unknown', exitCode: error.exitCode ?? null });
    }
  });

  return router;
}

module.exports = createSoftwareRouter;
