'use strict';

const { normalizeTargetDir } = require('./validation');

const BUNDLES = [
  {
    id: 'lnmp', name: 'LNMP', category: '架构方案', description: 'Nginx、PHP 与 MySQL 的常用生产 Web 栈。',
    versions: ['stable', 'common-lts'], components: ['nginx', 'php', 'mysql'], healthChecks: ['Nginx 配置与服务', 'PHP 运行时与 FPM', 'MySQL 服务就绪'],
    profiles: { stable: ['system', 'system', 'system'], 'common-lts': ['1.24', '8.2', '8.0'] },
    installMode: 'sequential', source: '发行版包或官方二进制回退',
  },
  {
    id: 'lamp', name: 'LAMP', category: '架构方案', description: 'Apache、PHP 与 MySQL 的经典 Web 栈。',
    versions: ['stable', 'common-lts'], components: ['apache', 'php', 'mysql'], healthChecks: ['Apache 配置与服务', 'PHP 运行时与 FPM', 'MySQL 服务就绪'],
    profiles: { stable: ['system', 'system', 'system'], 'common-lts': ['2.4', '8.2', '8.0'] },
    installMode: 'sequential', source: '发行版包或官方二进制回退',
  },
  {
    id: 'lapp', name: 'LAPP', category: '架构方案', description: 'Apache、PHP 与 PostgreSQL 的 Web 栈。',
    versions: ['stable', 'common-lts'], components: ['apache', 'php', 'postgresql'], healthChecks: ['Apache 配置与服务', 'PHP 运行时与 FPM', 'PostgreSQL 服务就绪'],
    profiles: { stable: ['system', 'system', 'system'], 'common-lts': ['2.4', '8.2', '16'] },
    installMode: 'sequential', source: '发行版包或官方二进制回退',
  },
  {
    id: 'lntp', name: 'LNTP', category: '架构方案', description: 'Nginx、Tomcat 与 PostgreSQL 的 Java Web 栈。',
    versions: ['stable', 'common-lts'], components: ['nginx', 'tomcat', 'postgresql'], healthChecks: ['Nginx 配置与服务', 'Tomcat 托管服务', 'PostgreSQL 服务就绪'],
    profiles: { stable: ['system', 'system', 'system'], 'common-lts': ['1.24', '10.1', '16'] },
    installMode: 'sequential', source: '发行版包或官方二进制回退',
  },
  {
    id: 'latp', name: 'LATP', category: '架构方案', description: 'Apache、Tomcat 与 PostgreSQL 的 Java Web 栈。',
    versions: ['stable', 'common-lts'], components: ['apache', 'tomcat', 'postgresql'], healthChecks: ['Apache 配置与服务', 'Tomcat 托管服务', 'PostgreSQL 服务就绪'],
    profiles: { stable: ['system', 'system', 'system'], 'common-lts': ['2.4', '10.1', '16'] },
    installMode: 'sequential', source: '发行版包或官方二进制回退',
  },
  {
    id: 'k3s-single', name: 'K3s 单节点', category: '云原生', description: '轻量 Kubernetes 单节点生产基线，后续可扩展多节点。',
    versions: ['v1.36.1+k3s1', 'v1.35.5+k3s1'], components: [], healthChecks: ['k3s kubectl get nodes', 'systemctl is-active k3s'],
    installMode: 'official-installer', source: 'K3s 官方安装器', requires: ['root', '禁用 swap', '容器运行时'],
  },
];

function clone(value) { return JSON.parse(JSON.stringify(value)); }
function listBundles() { return clone(BUNDLES); }
function getBundle(id) { const item = BUNDLES.find(bundle => bundle.id === String(id || '')); return item ? clone(item) : null; }
function buildBundlePlan(input = {}) {
  const bundle = getBundle(input.bundleId);
  if (!bundle) throw new Error('不支持的架构方案');
  const version = String(input.version || bundle.versions[0]);
  if (!bundle.versions.includes(version)) throw new Error('不支持的方案版本');
  const targetDir = normalizeTargetDir(input.targetDir || '/opt/server-panel/software', '部署目录无效');
  const profile = bundle.profiles?.[version] || [];
  return { bundleId: bundle.id, name: bundle.name, version, targetDir, steps: bundle.components.map((softwareId, index) => ({ order: index + 1, softwareId, version: profile[index] || 'system', action: 'install' })), healthChecks: bundle.healthChecks, source: bundle.source, installMode: bundle.installMode, requires: bundle.requires || [] };
}

module.exports = { listBundles, getBundle, buildBundlePlan };
