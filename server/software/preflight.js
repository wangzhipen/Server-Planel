'use strict';

const {
  PLATFORM_PROBE_COMMAND,
  validateInstallRequest,
  parsePlatformProbe,
  buildUninstallPlan,
  packageProbeCommand,
  installedVersionMatches,
  normalizeInstalledVersion,
} = require('./installer');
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
  if (typeof hooks.onStage === 'function') hooks.onStage('connecting', '正在连接 SSH 并识别服务器环境');

  let probe;
  try { probe = await runSshCommand(input, PLATFORM_PROBE_COMMAND, { timeoutMs: 20000, signal: hooks.signal }); }
  catch (error) { throw stageError(error, 'probe'); }
  if (probe.code !== 0) throw stageError(new Error(probe.stderr.trim() || '服务器环境探测失败'), 'probe', probe.code);

  const platform = parsePlatformProbe(probe.stdout);
  if (typeof hooks.onPlatform === 'function') hooks.onPlatform(platform);
  if (typeof hooks.onStage === 'function') {
    hooks.onStage('resolving', input.operation === 'uninstall'
      ? '正在生成卸载计划并检查已安装版本'
      : '正在解析目标仓库中的二进制版本');
  }

  try {
    const plan = input.operation === 'uninstall'
      ? buildUninstallPlan(request, platform)
      : await resolveRemoteInstallPlan(input, request, platform, { signal: hooks.signal });
    if (input.operation === 'uninstall') {
      const packageProbe = await runSshCommand(input, packageProbeCommand(plan.packageManager, plan.packageName), { timeoutMs: 10000, signal: hooks.signal });
      if (packageProbe.code !== 0) {
        throw stageError(new Error(`目标服务器未安装 ${plan.packageName}，未执行卸载`), 'uninstall-preflight', packageProbe.code);
      }
      const installedVersion = normalizeInstalledVersion(plan.packageManager, plan.packageName, packageProbe.stdout);
      if (!installedVersionMatches(request.version, installedVersion)) {
        throw stageError(new Error(`已安装版本 ${installedVersion} 与请求版本 ${request.version} 不匹配，未执行卸载`), 'uninstall-preflight', 31);
      }
      plan.installedVersion = installedVersion;
    }
    return { request, platform, plan };
  } catch (error) {
    throw stageError(error, error.stage || 'repository', error.exitCode);
  }
}

module.exports = { preflightSoftware, stageError };
