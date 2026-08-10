'use strict';

const { getSoftware } = require('./catalog');
const {
  PLATFORM_PROBE_COMMAND,
  validateInstallRequest,
  parsePlatformProbe,
  buildInstallPlan,
  buildRepositoryVersionCommand,
  resolveRepositoryVersion,
  canUseOfficialBinaryFallback,
  nginxOfficialProbeCommand,
} = require('./installer');
const { runSshCommand } = require('./ssh');
const { getOfficialBinaryFallback } = require('./official-binary');

function extractQueryOutput(output, index) {
  const normalized = String(output || '').replace(/\r/g, '');
  const begin = `__PANEL_QUERY_${index}_BEGIN__\n`;
  const end = `__PANEL_QUERY_${index}_END__`;
  const startIndex = normalized.indexOf(begin);
  const endIndex = normalized.indexOf(end, startIndex + begin.length);
  if (startIndex < 0 || endIndex < 0) return '';
  return normalized.slice(startIndex + begin.length, endIndex).trim();
}

function buildOfficialProbeCommand(candidates) {
  if (!candidates.length) return '';
  const lines = [
    'if ! PANEL_PROBE_DIR=$(mktemp -d "${TMPDIR:-/tmp}/panel-official.XXXXXX"); then exit 44; fi',
    'trap \'find "$PANEL_PROBE_DIR" -xdev -type f -delete 2>/dev/null; rmdir "$PANEL_PROBE_DIR" 2>/dev/null || true\' EXIT',
  ];
  candidates.forEach((candidate, index) => {
    lines.push(
      `( ${candidate.descriptor.probe.replace(/\n/g, '\n  ')}\n) > "$PANEL_PROBE_DIR/${index}.out" 2>&1 &`,
      `PANEL_PROBE_PID_${index}=$!`,
    );
  });
  candidates.forEach((_candidate, index) => lines.push(`wait "$PANEL_PROBE_PID_${index}" || true`));
  candidates.forEach((_candidate, index) => {
    lines.push(
      `printf '%s\\n' '__PANEL_OFFICIAL_${index}_BEGIN__'`,
      `cat "$PANEL_PROBE_DIR/${index}.out" 2>/dev/null || true`,
      `printf '%s\\n' '__PANEL_OFFICIAL_${index}_END__'`,
    );
  });
  return lines.join('\n');
}

function extractOfficialProbeOutput(output, index) {
  const normalized = String(output || '').replace(/\r/g, '');
  const begin = `__PANEL_OFFICIAL_${index}_BEGIN__\n`;
  const end = `__PANEL_OFFICIAL_${index}_END__`;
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
    } catch (error) { return { version, error }; }
  });
  const queryGroups = new Map();
  versions.filter(item => item.command).forEach(item => {
    const key = ['dnf', 'yum'].includes(item.plan.packageManager)
      ? `${item.plan.packageManager}:${software.id}`
      : item.command;
    if (!queryGroups.has(key)) queryGroups.set(key, []);
    queryGroups.get(key).push(item);
  });
  const commands = [];
  queryGroups.forEach(items => {
    const first = items[0];
    const queryCommand = ['dnf', 'yum'].includes(first.plan.packageManager)
      ? buildRepositoryVersionCommand(first.plan, [...new Set(items.map(item => item.plan.packageName))])
      : first.command;
    items.forEach(item => { item.queryCommand = queryCommand; });
    if (!commands.includes(queryCommand)) commands.push(queryCommand);
  });
  const outputByCommand = new Map();
  if (commands.length) {
    const combinedCommand = commands.map((command, index) => [
      `printf '%s\\n' '__PANEL_QUERY_${index}_BEGIN__'`, command,
      `printf '%s\\n' '__PANEL_QUERY_${index}_END__'`,
    ].join('\n')).join('\n');
    const query = await runCommand(input, combinedCommand, { timeoutMs: 20000 });
    if (query.code === 0) commands.forEach((command, index) => outputByCommand.set(command, extractQueryOutput(query.stdout, index)));
  }
  const resolvedVersions = versions.map(item => {
    if (item.error) return { version: item.version, available: false, reason: item.error.message };
    try {
      const repositoryVersion = resolveRepositoryVersion(item.plan, outputByCommand.get(item.queryCommand || item.command));
      return { version: item.version, available: true, packageName: item.plan.packageName, repositoryVersion };
    } catch (error) { return { version: item.version, available: false, packageName: item.plan.packageName, reason: error.message }; }
  });

  const officialCandidates = resolvedVersions.flatMap((item, index) => {
    if (item.available || versions[index].error) return [];
    const request = { softwareId: software.id, version: item.version, targetDir: input.targetDir };
    const descriptor = getOfficialBinaryFallback(request, platform);
    if (!descriptor) return [];
    return [{ item, index, descriptor }];
  });
  let officialOutput = '';
  if (officialCandidates.length) {
    const officialProbe = await runCommand(input, buildOfficialProbeCommand(officialCandidates), { timeoutMs: 60000 });
    if (officialProbe.code === 0) officialOutput = officialProbe.stdout;
  }
  let nginxOfficialReady = false;
  if (software.id === 'nginx' && ['dnf', 'yum'].includes(platform.packageManager)) {
    const nginxProbeCommand = nginxOfficialProbeCommand(platform);
    if (nginxProbeCommand) {
      const nginxProbe = await runCommand(input, nginxProbeCommand, { timeoutMs: 30000 });
      nginxOfficialReady = nginxProbe.code === 0 && String(nginxProbe.stdout || '').includes('OFFICIAL_READY');
    }
  }
  let usedOfficialFallback = false;
  officialCandidates.forEach((candidate, probeIndex) => {
    const ready = extractOfficialProbeOutput(officialOutput, probeIndex).includes('OFFICIAL_READY');
    if (!ready) return;
    const current = resolvedVersions[candidate.index];
    resolvedVersions[candidate.index] = {
      version: current.version,
      available: true,
      packageName: candidate.descriptor.packageName,
      source: 'official-binary',
      sourceLabel: candidate.descriptor.sourceLabel,
      reason: '发行版仓库无匹配包，已探测到官网二进制源',
    };
    usedOfficialFallback = true;
  });

  const nginxFallback = resolvedVersions.map((item, index) => {
    if (item.available || item.version !== 'system') return item;
    const request = { softwareId: software.id, version: item.version, targetDir: input.targetDir };
    return nginxOfficialReady && canUseOfficialBinaryFallback(request, platform)
      ? { ...item, available: true, packageName: item.packageName || 'nginx', source: 'nginx-official', sourceLabel: 'nginx.org 官方签名仓库', reason: '发行版仓库无匹配包，已启用 nginx.org 官方签名仓库' }
      : item;
  });
  const fallbackVersions = nginxFallback.filter((item, index) => item.source === 'nginx-official' && !resolvedVersions[index].available);
  if (fallbackVersions.length) usedOfficialFallback = true;
  const finalVersions = nginxFallback;
  const fallbackLabels = [...new Set(finalVersions.filter(item => item.available && item.source && item.source !== 'native-package').map(item => item.sourceLabel || item.source))];
  const result = { softwareId: software.id, platform, fallback: usedOfficialFallback, versions: finalVersions };
  if (fallbackLabels.length) result.fallbackReason = `发行版仓库无可用包时，将按架构探测并使用：${fallbackLabels.join('、')}`;
  else if (!finalVersions.some(item => item.available)) result.fallbackReason = '目标服务器仓库没有可用版本，且没有可验证的官方二进制源，已阻止安装';
  return result;
}

module.exports = { inspectSoftwareCompatibility, extractQueryOutput, extractOfficialProbeOutput };
