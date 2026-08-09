'use strict';

const { buildInstallPlan, buildRepositoryVersionCommand, resolveRepositoryVersion } = require('./installer');
const { runSshCommand } = require('./ssh');

async function resolveRemoteInstallPlan(sshInput, request, platform) {
  const preliminary = buildInstallPlan(request, platform);
  const versionResult = await runSshCommand(sshInput, buildRepositoryVersionCommand(preliminary), { timeoutMs: 30000 });
  if (versionResult.code !== 0) {
    const error = new Error(versionResult.stderr.trim() || '读取软件仓库版本失败');
    error.stage = 'repository';
    error.exitCode = versionResult.code;
    throw error;
  }
  const repositoryVersion = resolveRepositoryVersion(preliminary, versionResult.stdout);
  return buildInstallPlan(request, platform, repositoryVersion);
}

module.exports = { resolveRemoteInstallPlan };
