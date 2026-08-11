'use strict';

const { buildBundlePlan } = require('./bundles');
const { getSoftware } = require('./catalog');
const { preflightSoftware } = require('./preflight');
const { runSshCommand } = require('./ssh');
const { PLATFORM_PROBE_COMMAND, parsePlatformProbe } = require('./installer');

function shellQuote(value) { return `'${String(value).replace(/'/g, `'"'"'`)}'`; }

function serviceHealthCommand(plan = {}) {
  if (!plan.serviceName) return '';
  if (plan.initSystem === 'systemd') return `systemctl is-active --quiet ${shellQuote(plan.serviceName)}`;
  if (plan.initSystem === 'openrc') return `rc-service ${shellQuote(plan.serviceName)} status >/dev/null`;
  return `printf '%s\n' ${shellQuote(`无法确认 ${plan.serviceName} 的服务管理器`)} >&2; exit 34`;
}

function buildBundleHealthScript(resolvedSteps) {
  const lines = ['set -eu'];
  for (const entry of resolvedSteps) {
    const { softwareId, plan = {} } = entry;
    lines.push(`printf '%s\n' ${shellQuote(`[验收] ${softwareId}`)}`);
    const service = serviceHealthCommand(plan);
    if (service) lines.push(service);
    if (softwareId === 'nginx') lines.push('nginx -t');
    if (softwareId === 'apache') lines.push("if command -v apache2ctl >/dev/null 2>&1; then apache2ctl -t; elif command -v apachectl >/dev/null 2>&1; then apachectl -t; else printf '%s\\n' '未找到 Apache 配置检查命令' >&2; exit 35; fi");
    if (softwareId === 'php') lines.push('php -v >/dev/null');
    if (softwareId === 'mysql') lines.push("if command -v mysqladmin >/dev/null 2>&1; then mysqladmin ping --silent; elif command -v mariadb-admin >/dev/null 2>&1; then mariadb-admin ping --silent; else printf '%s\\n' '未找到 MySQL/MariaDB 就绪检查命令' >&2; exit 35; fi");
    if (softwareId === 'postgresql') lines.push("command -v pg_isready >/dev/null 2>&1 && pg_isready >/dev/null");
    if (softwareId === 'tomcat' && !plan.serviceName) lines.push("printf '%s\\n' 'Tomcat 官方归档未注册为托管服务，不能作为生产架构验收' >&2; exit 35");
  }
  return `${lines.join('\n')}\n`;
}

const K3S_INSTALLER_SHA256 = Object.freeze({
  'v1.36.1+k3s1': '46177d4c99440b4c0311b67233823a8e8a2fc09693f6c89af1a7161e152fbfad',
  'v1.35.5+k3s1': '8598e002e61d658fed7b7542fc6d2c66d8da6eae69e088830105d2ee1ffb6d91',
});

function buildK3sSingleNodeScript(bundlePlan) {
  if (bundlePlan.bundleId !== 'k3s-single' || !/^v1\.\d+\.\d+\+k3s\d+$/.test(bundlePlan.version)) throw new Error('K3s 版本格式无效');
  const workspace = `${bundlePlan.targetDir}/k3s/${bundlePlan.version}`;
  const encodedVersion = encodeURIComponent(bundlePlan.version);
  const installerUrl = `https://raw.githubusercontent.com/k3s-io/k3s/${encodedVersion}/install.sh`;
  const installerSha256 = K3S_INSTALLER_SHA256[bundlePlan.version];
  if (!installerSha256) throw new Error('K3s 官方安装器缺少已审核的完整性摘要');
  return `#!/bin/sh
set -eu
export LC_ALL=C
WORKSPACE=${shellQuote(workspace)}
VERSION=${shellQuote(bundlePlan.version)}
INSTALLER=${shellQuote(`${workspace}/install-k3s.sh`)}
printf '%s\n' '[1/5] 校验 K3s 单节点生产前置条件'
if [ "$(id -u)" -ne 0 ]; then printf '%s\n' 'K3s 部署需要 root 权限' >&2; exit 21; fi
command -v systemctl >/dev/null 2>&1 || { printf '%s\n' 'K3s 单节点部署需要 systemd' >&2; exit 22; }
CPU_COUNT=$(getconf _NPROCESSORS_ONLN 2>/dev/null || printf 0)
MEM_KB=$(awk '/MemTotal/ {print $2; exit}' /proc/meminfo 2>/dev/null || printf 0)
if [ "$CPU_COUNT" -lt 2 ] || [ "$MEM_KB" -lt 1900000 ]; then printf '%s\n' 'K3s 单节点至少需要 2 CPU 和 2GB 内存' >&2; exit 23; fi
if [ -r /proc/swaps ] && [ "$(awk 'END {print NR}' /proc/swaps)" -gt 1 ]; then printf '%s\n' 'K3s 部署前必须禁用 swap' >&2; exit 24; fi
install -d -m 0755 "$WORKSPACE"
printf '%s\n' '[2/5] 下载固定版本的 K3s 官方安装器'
if command -v curl >/dev/null 2>&1; then curl --fail --silent --show-error --location --retry 2 --connect-timeout 8 --max-time 120 ${shellQuote(installerUrl)} -o "$INSTALLER";
elif command -v wget >/dev/null 2>&1; then wget --quiet --timeout=120 --tries=3 -O "$INSTALLER" ${shellQuote(installerUrl)};
else printf '%s\n' '缺少 curl 或 wget' >&2; exit 44; fi
chmod 0700 "$INSTALLER"
if command -v sha256sum >/dev/null 2>&1; then INSTALLER_SHA=$(sha256sum "$INSTALLER" | awk '{print $1}');
elif command -v openssl >/dev/null 2>&1; then INSTALLER_SHA=$(openssl dgst -sha256 "$INSTALLER" | awk '{print $NF}');
else printf '%s\n' '缺少 sha256sum 或 openssl，无法验证 K3s 官方安装器' >&2; exit 45; fi
[ "$INSTALLER_SHA" = ${shellQuote(installerSha256)} ] || { printf '%s\n' 'K3s 官方安装器完整性校验失败' >&2; exit 45; }
grep -q 'INSTALL_K3S_VERSION' "$INSTALLER" || { printf '%s\n' 'K3s 官方安装器内容校验失败' >&2; exit 45; }
printf '%s\n' '[3/5] 安装并启动固定版本 K3s'
INSTALL_K3S_VERSION="$VERSION" INSTALL_K3S_EXEC='server --write-kubeconfig-mode=640' "$INSTALLER"
printf '%s\n' '[4/5] 等待 Kubernetes 节点 Ready'
systemctl is-active --quiet k3s
READY=0
for attempt in $(seq 1 60); do
  if /usr/local/bin/k3s kubectl get nodes --no-headers 2>/dev/null | grep -Eq '[[:space:]]Ready[[:space:]]'; then READY=1; break; fi
  sleep 3
done
if [ "$READY" -ne 1 ]; then printf '%s\n' 'K3s 服务已启动，但节点未在 180 秒内进入 Ready' >&2; exit 46; fi
printf '%s\n' '[5/5] 记录安装与验收结果'
{
  printf 'bundle=k3s-single\n'
  printf 'version=%s\n' "$VERSION"
  printf 'installed_at=%s\n' "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  /usr/local/bin/k3s kubectl get nodes -o wide
} > "$WORKSPACE/install-info.txt"
printf '%s\n' 'INSTALL_SUCCESS'
`;
}

function buildK3sPreflightScript(bundlePlan) {
  const installerUrl = `https://raw.githubusercontent.com/k3s-io/k3s/${encodeURIComponent(bundlePlan.version)}/install.sh`;
  return `set -eu
[ "$(id -u)" -eq 0 ] || { printf '%s\n' 'K3s 部署需要 root 权限' >&2; exit 21; }
command -v systemctl >/dev/null 2>&1 || { printf '%s\n' 'K3s 单节点部署需要 systemd' >&2; exit 22; }
[ "$(getconf _NPROCESSORS_ONLN 2>/dev/null || printf 0)" -ge 2 ] || { printf '%s\n' 'K3s 单节点至少需要 2 CPU' >&2; exit 23; }
[ "$(awk '/MemTotal/ {print $2; exit}' /proc/meminfo 2>/dev/null || printf 0)" -ge 1900000 ] || { printf '%s\n' 'K3s 单节点至少需要 2GB 内存' >&2; exit 23; }
[ ! -r /proc/swaps ] || [ "$(awk 'END {print NR}' /proc/swaps)" -le 1 ] || { printf '%s\n' 'K3s 部署前必须禁用 swap' >&2; exit 24; }
if command -v curl >/dev/null 2>&1; then curl --fail --silent --location --range 0-0 --connect-timeout 8 --max-time 20 ${shellQuote(installerUrl)} >/dev/null;
elif command -v wget >/dev/null 2>&1; then wget --quiet --spider --timeout=20 ${shellQuote(installerUrl)};
else printf '%s\n' '缺少 curl 或 wget' >&2; exit 44; fi
printf '%s\n' 'K3S_PREFLIGHT_OK'
`;
}

async function preflightSoftwareBundle(input, hooks = {}) {
  const bundlePlan = buildBundlePlan(input);
  const runCommand = hooks.runCommand || runSshCommand;
  const preflight = hooks.preflight || preflightSoftware;
  if (bundlePlan.bundleId === 'k3s-single') {
    const platformProbe = await runCommand(input, PLATFORM_PROBE_COMMAND, { timeoutMs: 20000, maxCaptureBytes: 64 * 1024, signal: hooks.signal });
    if (platformProbe.code !== 0) throw new Error(platformProbe.stderr.trim() || '目标系统识别失败');
    const result = await runCommand(input, buildK3sPreflightScript(bundlePlan), { timeoutMs: 30000, maxCaptureBytes: 64 * 1024, signal: hooks.signal });
    if (result.code !== 0) throw new Error(result.stderr.trim() || 'K8s 单节点前置条件检查失败');
    return { bundlePlan, platform: parsePlatformProbe(platformProbe.stdout), steps: [] };
  }
  const steps = [];
  let platform = null;
  for (const step of bundlePlan.steps) {
    const resolved = await preflight({ ...input, softwareId: step.softwareId, version: step.version, targetDir: bundlePlan.targetDir }, { signal: hooks.signal });
    platform ||= resolved.platform;
    steps.push({ softwareId: step.softwareId, version: step.version, packageName: resolved.plan.packageName, sourceLabel: resolved.plan.sourceLabel || resolved.plan.fallbackReason || '发行版仓库' });
  }
  return { bundlePlan, platform, steps };
}

async function installSoftwareBundle(input, hooks = {}) {
  const bundlePlan = buildBundlePlan(input);
  const preflight = hooks.preflight || preflightSoftware;
  const runCommand = hooks.runCommand || runSshCommand;
  const completed = [];
  const resolvedSteps = [];
  if (bundlePlan.bundleId === 'k3s-single') {
    hooks.onStage?.('k3s-preflight', 'K3s: 校验资源、systemd 与官方发布源');
    const result = await runCommand(input, buildK3sSingleNodeScript(bundlePlan), {
      timeoutMs: 45 * 60 * 1000, maxCaptureBytes: 256 * 1024, pty: true, signal: hooks.signal,
      onStdout: data => hooks.onOutput?.('stdout', data), onStderr: data => hooks.onOutput?.('stderr', data),
    });
    if (result.code !== 0) { const error = new Error(`K3s 单节点部署失败，状态码 ${result.code}`); error.stage = 'k3s-install'; error.exitCode = result.code; throw error; }
    completed.push({ softwareId: 'k3s', version: bundlePlan.version, workspace: `${bundlePlan.targetDir}/k3s/${bundlePlan.version}` });
    return { bundlePlan, completed };
  }
  if (bundlePlan.installMode !== 'sequential') throw new Error(`${bundlePlan.name} 需要专用部署器，当前仅提供经过验证的部署清单`);
  for (const step of bundlePlan.steps) {
    const software = getSoftware(step.softwareId);
    if (!software) throw new Error(`架构方案包含未知组件: ${step.softwareId}`);
    const request = { ...input, softwareId: software.id, version: step.version || software.defaultVersion, targetDir: bundlePlan.targetDir, operation: 'install' };
    hooks.onStep?.({ type: 'start', step, software, completed: [...completed] });
    const resolved = await preflight(request, {
      signal: hooks.signal,
      onStage: (stage, message) => hooks.onStage?.(stage, `${software.name}: ${message}`),
      onPlatform: platform => hooks.onPlatform?.(platform),
    });
    hooks.onPlan?.({ software, plan: { ...resolved.plan, script: undefined } });
    resolvedSteps.push({ softwareId: software.id, platform: resolved.platform, plan: resolved.plan });
    const result = await runCommand(request, resolved.plan.script, {
      timeoutMs: 45 * 60 * 1000,
      maxCaptureBytes: 256 * 1024,
      pty: true,
      signal: hooks.signal,
      onStdout: data => hooks.onOutput?.('stdout', data),
      onStderr: data => hooks.onOutput?.('stderr', data),
    });
    if (result.code !== 0) {
      const error = new Error(`${software.name} 安装命令退出，状态码 ${result.code}`);
      error.stage = 'bundle-install'; error.exitCode = result.code; error.completed = [...completed];
      throw error;
    }
    completed.push({ softwareId: software.id, version: request.version, workspace: resolved.plan.workspace });
    hooks.onStep?.({ type: 'complete', step, software, completed: [...completed] });
  }
  hooks.onStage?.('bundle-health', `${bundlePlan.name}: 执行方案级安装后可用性验收`);
  const healthScript = buildBundleHealthScript(resolvedSteps);
  const healthResult = await runCommand(input, healthScript, {
    timeoutMs: 5 * 60 * 1000,
    maxCaptureBytes: 128 * 1024,
    pty: true,
    signal: hooks.signal,
    onStdout: data => hooks.onOutput?.('stdout', data),
    onStderr: data => hooks.onOutput?.('stderr', data),
  });
  if (healthResult.code !== 0) {
    const error = new Error(`${bundlePlan.name} 安装完成，但方案可用性验收失败，状态码 ${healthResult.code}`);
    error.stage = 'bundle-health'; error.exitCode = healthResult.code; error.completed = [...completed];
    throw error;
  }
  return { bundlePlan, completed };
}

module.exports = { installSoftwareBundle, preflightSoftwareBundle, buildK3sSingleNodeScript, buildK3sPreflightScript, buildBundleHealthScript };
