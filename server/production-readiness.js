'use strict';

function check(id, label, status, message) { return { id, label, status, message }; }
function enabled(value) { return String(value || '').toLowerCase() === 'true'; }

function evaluateProductionReadiness({ env = process.env, tlsEnabled = false, storageWritable = false } = {}) {
  const proxyTransport = enabled(env.TLS_TERMINATED_BY_PROXY) && Boolean(String(env.TRUST_PROXY || '').trim());
  const jwtStrong = String(env.PANEL_JWT_SECRET || '').length >= 32;
  const authFile = Boolean(String(env.PANEL_AUTH_FILE || '').trim());
  const authEnvironment = Boolean(env.PANEL_AUTH_USER) && String(env.PANEL_AUTH_PASSWORD || '').length >= 12;
  const hostVerification = enabled(env.REQUIRE_SSH_HOST_KEY) && Boolean(String(env.SSH_HOST_KEY_FINGERPRINTS || '').trim());
  const checks = [
    check('transport', 'HTTPS 传输', tlsEnabled || proxyTransport ? 'pass' : 'fail', tlsEnabled ? '服务端 TLS 已启用' : proxyTransport ? '由受信反向代理终止 TLS' : '未配置 TLS 或受信反向代理'),
    check('jwt', '会话签名', jwtStrong ? 'pass' : 'fail', jwtStrong ? 'JWT 签名密钥长度符合要求' : 'PANEL_JWT_SECRET 至少需要 32 个字符'),
    check('authentication', '后台登录', authFile || authEnvironment ? 'pass' : 'fail', authFile ? '使用独立认证文件' : authEnvironment ? '使用部署环境凭据' : '未配置有效登录凭据'),
    check('host-key', 'SSH 主机校验', hostVerification ? 'pass' : 'fail', hostVerification ? '已强制校验已登记指纹' : '必须启用 SSH 主机指纹校验'),
    check('storage', '持久化目录', storageWritable ? 'pass' : 'fail', storageWritable ? '上传目录可写' : '上传目录不可写'),
    check('auth-file', '密码轮换', authFile ? 'pass' : 'warning', authFile ? '支持面板内安全修改密码' : '建议配置 PANEL_AUTH_FILE 以支持密码轮换'),
    check('data-paths', '数据目录隔离', env.PANEL_UPLOAD_DIR && env.PANEL_LOG_DIR ? 'pass' : 'warning', env.PANEL_UPLOAD_DIR && env.PANEL_LOG_DIR ? '上传与审计目录已外置' : '建议将上传和审计日志移出发布目录'),
  ];
  const blockers = checks.filter(item => item.status === 'fail').length;
  const warnings = checks.filter(item => item.status === 'warning').length;
  return { status: blockers ? 'blocked' : warnings ? 'attention' : 'ready', blockers, warnings, checks };
}

function assertProductionConfiguration(readiness) {
  if (!readiness?.blockers) return readiness;
  const failed = readiness.checks.filter(item => item.status === 'fail').map(item => item.label).join('、');
  throw new Error(`生产配置未通过：${failed}`);
}

module.exports = { evaluateProductionReadiness, assertProductionConfiguration };
