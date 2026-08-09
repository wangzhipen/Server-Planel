'use strict';

const express = require('express');
const { listSoftware } = require('../software/catalog');
const { PLATFORM_PROBE_COMMAND, validateInstallRequest, parsePlatformProbe } = require('../software/installer');
const { runSshCommand } = require('../software/ssh');
const { resolveRemoteInstallPlan } = require('../software/remote-plan');

function publicPlan(plan) {
  const { script, ...safePlan } = plan;
  return safePlan;
}

function createSoftwareRouter() {
  const router = express.Router();

  router.get('/software/catalog', (req, res) => {
    res.json({ success: true, catalog: listSoftware() });
  });

  router.post('/software/preflight', async (req, res) => {
    try {
      const request = validateInstallRequest(req.body);
      const result = await runSshCommand(req.body, PLATFORM_PROBE_COMMAND, { timeoutMs: 30000 });
      if (result.code !== 0) throw new Error(result.stderr.trim() || '服务器环境探测失败');
      const platform = parsePlatformProbe(result.stdout);
      const plan = await resolveRemoteInstallPlan(req.body, request, platform);
      res.json({ success: true, platform, plan: publicPlan(plan) });
    } catch (error) {
      const badRequest = /不支持|无效|缺少|非法|绝对路径/.test(error.message);
      res.status(badRequest ? 400 : 502).json({ success: false, message: error.message });
    }
  });

  return router;
}

module.exports = createSoftwareRouter;
