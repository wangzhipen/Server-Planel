'use strict';

const { getSoftware } = require('./catalog');
const {
  PLATFORM_PROBE_COMMAND,
  validateInstallRequest,
  parsePlatformProbe,
  buildInstallPlan,
  buildRepositoryVersionCommand,
  resolveRepositoryVersion,
} = require('./installer');
const { runSshCommand } = require('./ssh');

function extractQueryOutput(output, index) {
  const normalized = String(output || '').replace(/\r/g, '');
  const begin = `__PANEL_QUERY_${index}_BEGIN__\n`;
  const end = `__PANEL_QUERY_${index}_END__`;
  const startIndex = normalized.indexOf(begin);
  const endIndex = normalized.indexOf(end, startIndex + begin.length);
  if (startIndex < 0 || endIndex < 0) return '';
  return normalized.slice(startIndex + begin.length, endIndex).trim();
}

async function inspectSoftwareCompatibility(input, runCommand = runSshCommand) {
  const software = getSoftware(String(input.softwareId || ''));
  if (!software) throw new Error('不支持的软件');
  validateInstallRequest({ softwareId: software.id, version: software.defaultVersion, targetDir: input.targetDir });

  const probe = await runCommand(input, PLATFORM_PROBE_COMMAND, { timeoutMs: 20000 });
  if (probe.code !== 0) throw new Error(probe.stderr.trim() || '服务器环境探测失败');
  const platform = parsePlatformProbe(probe.stdout);

  const versions = software.versions.map(version => {
    try {
      const request = validateInstallRequest({ softwareId: software.id, version, targetDir: input.targetDir });
      const plan = buildInstallPlan(request, platform);
      return { version, plan, command: buildRepositoryVersionCommand(plan) };
    } catch (error) {
      return { version, error };
    }
  });

  const commands = [...new Set(versions.filter(item => item.command).map(item => item.command))];
  const outputByCommand = new Map();
  if (commands.length) {
    const combinedCommand = commands.map((command, index) => [
      `printf '%s\\n' '__PANEL_QUERY_${index}_BEGIN__'`,
      command,
      `printf '%s\\n' '__PANEL_QUERY_${index}_END__'`,
    ].join('\n')).join('\n');
    const query = await runCommand(input, combinedCommand, { timeoutMs: 20000 });
    if (query.code !== 0 || !String(query.stdout || '').trim()) {
      return {
        softwareId: software.id,
        platform,
        fallback: true,
        fallbackReason: '目标仓库没有可解析的版本信息，将使用发行版镜像中的最新二进制包',
        versions: versions.map(item => item.error
          ? { version: item.version, available: false, reason: item.error.message }
          : { version: item.version, available: true, fallback: true, packageName: item.plan.packageName, repositoryVersion: null }),
      };
    }
    commands.forEach((command, index) => outputByCommand.set(command, extractQueryOutput(query.stdout, index)));
  }

  const resolvedVersions = versions.map(item => {
      if (item.error) return { version: item.version, available: false, reason: item.error.message };
      try {
        const repositoryVersion = resolveRepositoryVersion(item.plan, outputByCommand.get(item.command));
        return { version: item.version, available: true, packageName: item.plan.packageName, repositoryVersion };
      } catch (error) {
        return { version: item.version, available: false, packageName: item.plan.packageName, reason: error.message };
      }
    });
  if (!resolvedVersions.some(item => item.available)) {
    return {
      softwareId: software.id,
      platform,
      fallback: true,
      fallbackReason: '目标仓库没有可用版本，将使用发行版镜像中的最新二进制包',
      versions: resolvedVersions.map(item => item.packageName
        ? { version: item.version, available: true, fallback: true, packageName: item.packageName, repositoryVersion: null }
        : item),
    };
  }
  return { softwareId: software.id, platform, versions: resolvedVersions };
}

module.exports = { inspectSoftwareCompatibility, extractQueryOutput };
