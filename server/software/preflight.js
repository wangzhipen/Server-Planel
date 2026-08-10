'use strict';

const { PLATFORM_PROBE_COMMAND, validateInstallRequest, parsePlatformProbe, buildUninstallPlan } = require('./installer');
const { runSshCommand } = require('./ssh');
const { resolveRemoteInstallPlan } = require('./remote-plan');

function stageError(error, stage, exitCode = null) {
  const normalized = error instanceof Error ? error : new Error(String(error));
  if (!normalized.stage) normalized.stage = stage;
  if (Number.isInteger(exitCode) && !Number.isInteger(normalized.exitCode)) normalized.exitCode = exitCode;
  return normalized;
}

async function preflightSoftware(input, hooks = {}) {
  let request;
  try { request = validateInstallRequest(input); } catch (error) { throw stageError(error, 'validation'); }
  if (typeof hooks.onStage === 'function') hooks.onStage('connecting', '正在连接 SSH 并识别服务器环境…');

  let probe;
  try { probe = await runSshCommand(input, PLATFORM_PROBE_COMMAND, { timeoutMs: 20000 }); }
  catch (error) { throw stageError(error, 'probe'); }
  if (probe.code !== 0) throw stageError(new Error(probe.stderr.trim() || '服务器环境探测失败'), 'probe', probe.code);

  const platform = parsePlatformProbe(probe.stdout);
  if (typeof hooks.onPlatform === 'function') hooks.onPlatform(platform);
  if (typeof hooks.onStage === 'function') hooks.onStage('resolving', '正在解析目标仓库中的二进制版本…');

  try {
    const plan = input.operation === 'uninstall'
      ? buildUninstallPlan(request, platform)
      : await resolveRemoteInstallPlan(input, request, platform);
    return { request, platform, plan };
  } catch (error) {
    throw stageError(error, error.stage || 'repository', error.exitCode);
  }
}

module.exports = { preflightSoftware, stageError };
