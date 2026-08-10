'use strict';

const { buildInstallPlan, buildRepositoryVersionCommand, resolveRepositoryVersion } = require('./installer');
const { runSshCommand } = require('./ssh');

async function resolveRemoteInstallPlan(sshInput, request, platform) {
  const preliminary = buildInstallPlan(request, platform);
  const versionResult = await runSshCommand(sshInput, buildRepositoryVersionCommand(preliminary), { timeoutMs: 15000 });
  const fallbackPlan = reason => {
    const fallback = buildInstallPlan(request, platform, null);
    fallback.strategy = 'native-package-fallback';
    fallback.fallback = true;
    fallback.fallbackReason = reason || '目标仓库没有可解析的版本信息，将使用发行版镜像中的最新二进制包';
    return fallback;
  };
  if (versionResult.code !== 0 || !String(versionResult.stdout || '').trim()) return fallbackPlan('目标仓库索引不可用，将使用发行版镜像中的最新二进制包');
  let repositoryVersion;
  try { repositoryVersion = resolveRepositoryVersion(preliminary, versionResult.stdout); }
  catch (error) { return fallbackPlan(`目标仓库没有匹配版本，将使用发行版镜像中的最新二进制包（${error.message}）`); }
  return buildInstallPlan(request, platform, repositoryVersion);
}

module.exports = { resolveRemoteInstallPlan };
