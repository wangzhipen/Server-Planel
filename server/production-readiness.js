'use strict';

function check(id, label, status, message) { return { id, label, status, message }; }
function enabled(value) { return String(value || '').toLowerCase() === 'true'; }

function evaluateProductionReadiness({ env = process.env, tlsEnabled = false, storageWritable = false, databaseReady = true } = {}) {
  const proxyTransport = enabled(env.TLS_TERMINATED_BY_PROXY) && Boolean(String(env.TRUST_PROXY || '').trim());
  const jwtStrong = String(env.PANEL_JWT_SECRET || '').length >= 32;
  const authFile = Boolean(String(env.PANEL_AUTH_FILE || '').trim());
  const authEnvironment = Boolean(env.PANEL_AUTH_USER) && String(env.PANEL_AUTH_PASSWORD || '').length >= 12;
  const hostVerification = enabled(env.REQUIRE_SSH_HOST_KEY) && Boolean(String(env.SSH_HOST_KEY_FINGERPRINTS || '').trim());
  const remoteDesktopEnabled = enabled(env.REMOTE_DESKTOP_ENABLED);
  const remoteDesktopSecret = /^[a-fA-F0-9]{32}$/.test(String(env.GUACAMOLE_JSON_SECRET || '').trim());
  let remoteDesktopSecure = false;
  try { remoteDesktopSecure = new URL(String(env.REMOTE_DESKTOP_URL || '')).protocol === 'https:'; } catch { remoteDesktopSecure = false; }
  const prometheusConfigured = Boolean(String(env.PROMETHEUS_URL || '').trim());
  const credentialKeySource = String(env.PANEL_CREDENTIAL_ENCRYPTION_KEY || '').trim();
  let credentialStorage = false;
  try { const decoded = Buffer.from(credentialKeySource, 'base64'); credentialStorage = decoded.length === 32 && decoded.toString('base64') === credentialKeySource; } catch { credentialStorage = false; }
  let prometheusSecure = false;
  try { const url = new URL(String(env.PROMETHEUS_URL || '')); prometheusSecure = url.protocol === 'https:' || ['localhost', '127.0.0.1', '::1'].includes(url.hostname) || enabled(env.PROMETHEUS_ALLOW_INSECURE_HTTP); } catch { prometheusSecure = false; }
  const checks = [
    check('transport', 'HTTPS 传输', tlsEnabled || proxyTransport ? 'pass' : 'fail', tlsEnabled ? '服务端 TLS 已启用' : proxyTransport ? '由受信反向代理终止 TLS' : '未配置 TLS 或受信反向代理'),
    check('jwt', '会话签名', jwtStrong ? 'pass' : 'fail', jwtStrong ? 'JWT 签名密钥长度符合要求' : 'PANEL_JWT_SECRET 至少需要 32 个字符'),
    check('authentication', '管理员登录', authFile || authEnvironment ? 'pass' : 'fail', authFile ? '使用独立管理员认证文件' : authEnvironment ? '使用部署环境管理员凭据' : '未配置有效管理员凭据'),
    check('host-key', 'SSH 主机校验', hostVerification ? 'pass' : 'fail', hostVerification ? '已强制校验已登记指纹' : '必须启用 SSH 主机指纹校验'),
    check('storage', '持久化目录', storageWritable ? 'pass' : 'fail', storageWritable ? '上传目录可写' : '上传目录不可写'),
    check('database', 'SQLite 配置库', databaseReady ? 'pass' : 'fail', databaseReady ? 'SQLite 配置库可用' : 'SQLite 配置库不可用'),
    check('credential-storage', '凭据加密存储', credentialStorage ? 'pass' : 'fail', credentialStorage ? '服务端 Credential 加密密钥可用' : 'PANEL_CREDENTIAL_ENCRYPTION_KEY 必须是 Base64 编码的 32 字节密钥'),
    check('auth-file', '密码轮换', authFile ? 'pass' : 'warning', authFile ? '支持面板内安全修改密码' : '建议配置 PANEL_AUTH_FILE 以支持密码轮换'),
    check('data-paths', '数据目录隔离', env.PANEL_UPLOAD_DIR && env.PANEL_LOG_DIR ? 'pass' : 'warning', env.PANEL_UPLOAD_DIR && env.PANEL_LOG_DIR ? '上传与审计目录已外置' : '建议将上传和审计日志移出发布目录'),
    check('remote-desktop', '远程桌面网关', remoteDesktopEnabled ? (remoteDesktopSecure && remoteDesktopSecret ? 'pass' : 'fail') : 'warning', remoteDesktopEnabled ? (remoteDesktopSecure && remoteDesktopSecret ? 'Guacamole JSON 短期认证与 HTTPS 已配置' : '必须配置 HTTPS 和 32 位十六进制 JSON 认证密钥') : '未启用远程桌面网关'),
    check('monitoring-backend', '开源监控后端', prometheusConfigured ? (prometheusSecure ? 'pass' : 'fail') : 'warning', prometheusConfigured ? (prometheusSecure ? 'Prometheus 后端已配置' : 'Prometheus 地址不符合传输安全要求') : '未配置 Prometheus，将使用 SSH 实时采样'),
  ];
  const blockers = checks.filter(item => item.status === 'fail').length;
  const warnings = checks.filter(item => item.status === 'warning').length;
  return { status: blockers ? 'blocked' : warnings ? 'attention' : 'ready', blockers, warnings, credentialStorage: credentialStorage ? 'ready' : 'unavailable', checks };
}

function assertProductionConfiguration(readiness) {
  if (!readiness?.blockers) return readiness;
  const failed = readiness.checks.filter(item => item.status === 'fail' && !['credential-storage', 'database'].includes(item.id)).map(item => item.label);
  if (!failed.length) return readiness;
  throw new Error(`生产配置未通过：${failed.join('、')}`);
}

module.exports = { evaluateProductionReadiness, assertProductionConfiguration };
