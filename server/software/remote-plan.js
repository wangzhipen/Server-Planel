'use strict';

const { buildInstallPlan, buildRepositoryVersionCommand, resolveRepositoryVersion, canUseOfficialBinaryFallback } = require('./installer');
const { runSshCommand } = require('./ssh');

async function resolveRemoteInstallPlan(sshInput, request, platform, options = {}) {
  const preliminary = buildInstallPlan(request, platform);
  const versionResult = await runSshCommand(sshInput, buildRepositoryVersionCommand(preliminary), { timeoutMs: 15000, signal: options.signal });
  const officialFallback = canUseOfficialBinaryFallback(request, platform);
  if (versionResult.code !== 0 || !String(versionResult.stdout || '').trim()) {
    if (officialFallback) return buildInstallPlan(request, platform, null, { source: 'nginx-official' });
    throw new Error('目标服务器软件仓库不可用，已阻止安装。请先修复仓库或配置官方二进制源');
  }
  let repositoryVersion;
  try { repositoryVersion = resolveRepositoryVersion(preliminary, versionResult.stdout); }
  catch (error) {
    if (officialFallback) return buildInstallPlan(request, platform, null, { source: 'nginx-official' });
    throw new Error(`目标服务器没有匹配的二进制版本：${error.message}`);
  }
  return buildInstallPlan(request, platform, repositoryVersion);
}

module.exports = { resolveRemoteInstallPlan };
