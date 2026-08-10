'use strict';

const { buildInstallPlan, buildRepositoryVersionCommand, resolveRepositoryVersion, canUseOfficialBinaryFallback, nginxOfficialProbeCommand } = require('./installer');
const { runSshCommand } = require('./ssh');
const { officialBinaryProbeCommand } = require('./official-binary');

async function resolveRemoteInstallPlan(sshInput, request, platform, options = {}) {
  const runCommand = options.runCommand || runSshCommand;
  const preliminary = buildInstallPlan(request, platform);
  const versionResult = await runCommand(sshInput, buildRepositoryVersionCommand(preliminary), { timeoutMs: 15000, signal: options.signal });
  const officialFallback = canUseOfficialBinaryFallback(request, platform);
  const fallbackSource = request.softwareId === 'nginx' ? 'nginx-official' : 'official-binary';
  const probeOfficialFallback = async () => {
    if (!officialFallback) return false;
    const command = request.softwareId === 'nginx' ? nginxOfficialProbeCommand(platform) : officialBinaryProbeCommand(request, platform);
    if (!command) return false;
    const result = await runCommand(sshInput, command, { timeoutMs: 30000, signal: options.signal });
    return result.code === 0 && String(result.stdout || '').includes('OFFICIAL_READY');
  };
  if (versionResult.code !== 0 || !String(versionResult.stdout || '').trim()) {
    if (await probeOfficialFallback()) return buildInstallPlan(request, platform, null, { source: fallbackSource });
    throw new Error('目标服务器软件仓库不可用，已阻止安装。请先修复仓库或配置官方二进制源');
  }
  let repositoryVersion;
  try { repositoryVersion = resolveRepositoryVersion(preliminary, versionResult.stdout); }
  catch (error) {
    if (await probeOfficialFallback()) return buildInstallPlan(request, platform, null, { source: fallbackSource });
    throw new Error(`目标服务器没有匹配的二进制版本：${error.message}`);
  }
  return buildInstallPlan(request, platform, repositoryVersion);
}

module.exports = { resolveRemoteInstallPlan };
