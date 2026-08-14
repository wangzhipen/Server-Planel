/**
 * 服务器面板后端
 * 功能：连接测试 / 文件上传 / STS Token / Web Shell (SSH) / 文件管理
 */
const express = require('express');
const multer = require('multer');
const path = require('path');
const fs = require('fs');
const crypto = require('crypto');
const { version: PANEL_VERSION } = require('./package.json');
const { createConnectionTicketStore } = require('./connection-ticket-store');
const http = require('http');
const https = require('https');
const { WebSocketServer } = require('ws');
const { Client: SSHClient } = require('ssh2');
const cors = require('cors');
const { mkdirp } = require('mkdirp');
const { authMiddleware, issueWsTicket, consumeWsTicket } = require('./middleware/auth');
const createAuthRouter = require('./routes/auth');
const { connectionRateLimit, uploadRateLimit, createRateLimit, createConcurrencyLimit } = require('./middleware/rateLimit');
const { auditLogger, writeAudit, writeAuditEntry, readLogs } = require('./middleware/logger');
const { buildAdminOverview } = require('./admin-overview');
const { evaluateProductionReadiness, assertProductionConfiguration } = require('./production-readiness');
const createFileRouter = require('./routes/files');
const createUploadRouter = require('./routes/upload');
const createSoftwareRouter = require('./routes/software');
const createSoftwareTaskRouter = require('./routes/software-tasks');
const createTransferRouter = require('./routes/transfers');
const createAiRouter = require('./routes/ai');
const createAiStreamRouter = require('./routes/ai-stream');
const createAiContextRouter = require('./routes/ai-context');
const createAiConversationRouter = require('./routes/ai-conversations');
const createAiProviderRouter = require('./routes/ai-providers');
const createAiUsageRouter = require('./routes/ai-usage');
const { attachSoftwareInstaller } = require('./software/websocket');
const { monitorCommandForPlatform, parseMonitorOutput } = require('./monitor-stats');
const { normalizeSshConfig } = require('./software/ssh');
const { readRemoteDesktopConfig, buildRemoteDesktopLaunch, probeRemoteDesktopTarget } = require('./remote-desktop');
const AggregateDiskStorage = require('./aggregate-disk-storage');
const { safeUploadFileName, validateUploadContentType } = require('./upload-policy');
const { readPrometheusConfig, collectPrometheusStats } = require('./prometheus-monitor');
const { createAssetRepository } = require('./repositories/asset-repository');
const { createHostRepository } = require('./repositories/host-repository');
const { createCredentialRepository } = require('./repositories/credential-repository');
const { createMigrationMappingRepository } = require('./repositories/migration-mapping-repository');
const { createSettingsRepository } = require('./repositories/settings-repository');
const { createMonitoringRepository } = require('./repositories/monitoring-repository');
const { createAlertingRepository } = require('./repositories/alerting-repository');
const { createSoftwareTaskRepository } = require('./repositories/software-task-repository');
const { createTransferRepository } = require('./repositories/transfer-repository');
const { createAiConversationRepository } = require('./repositories/ai-conversation-repository');
const { createAiUsageRepository } = require('./repositories/ai-usage-repository');
const { createSshSessionRepository } = require('./repositories/ssh-session-repository');
const { createAgentRepository } = require('./repositories/agent-repository');
const { createUserRepository } = require('./repositories/user-repository');
const { initDatabase, closeDatabase } = require('./db/database');
const { createHostConnectionResolver } = require('./services/host-connection');
const { MonitoringCollector } = require('./services/monitoring-collector');
const { MonitoringScheduler } = require('./services/monitoring-scheduler');
const { AlertEvaluationService } = require('./services/alert-evaluation');
const { NotificationWorker } = require('./services/notification-worker');
const { SoftwareTaskWorker } = require('./services/software-task-worker');
const { TransferCoordinator } = require('./services/transfer-coordinator');
const { createAIContextService } = require('./services/ai-context-service');
const { createAIProviderRegistry } = require('./services/ai-provider-registry');
const { sendWebhook } = require('./services/webhook-client');
const { createAlertRouter } = require('./routes/alerts');
const { createMonitoringRouter } = require('./routes/monitoring');
const createHostOperationsRouter = require('./routes/host-operations');
const { HostOperationsService } = require('./services/host-operations-service');
const { isCredentialStorageAvailable, decryptCredentialSecret } = require('./services/credential-crypto');
const createAssetRouter = require('./routes/assets');
const createAgentRouter = require('./routes/agents');
const { createAgentChannelRegistry } = require('./services/agent-channel');
const { createAgentTcpRelay } = require('./services/agent-tcp-relay');
const { createAgentFileTransfer } = require('./services/agent-file-transfer');
const { createAgentSessionManager } = require('./services/agent-session-manager');
const { normalizeMonitoringSample } = require('./services/monitoring-sample');
const { createUserAccessService } = require('./services/user-access-service');
const { createHostAccessResolver, createHostAccessMiddleware } = require('./services/host-access-resolver');
const { assertTransferTaskOwner } = require('./services/transfer-access');
const activeTerminalSessions = new Map();
const activeTerminalHostSessions = new Map();
const MAX_TERMINAL_SESSIONS_PER_USER = 5;
const monitorRateLimit = createRateLimit(120);
const monitorConcurrencyLimit = createConcurrencyLimit(4);
const batchConnectionRateLimit = createRateLimit(10);
const batchConnectionConcurrencyLimit = createConcurrencyLimit(2);
const aiRateLimit = createRateLimit(20);
const aiConcurrencyLimit = createConcurrencyLimit(2);
const agentRateLimit = createRateLimit(240);
const agentChannels = createAgentChannelRegistry();
const agentSessionManager = createAgentSessionManager();
const agentTcpRelay = createAgentTcpRelay({
  channels: agentChannels,
  sessions: agentSessionManager,
  bindHost: process.env.AGENT_RELAY_BIND_HOST || '127.0.0.1',
  advertiseHost: process.env.AGENT_RELAY_ADVERTISE_HOST || process.env.AGENT_RELAY_BIND_HOST || '127.0.0.1',
});
const agentFileTransfer = createAgentFileTransfer({ channels: agentChannels, sessions: agentSessionManager });

const app = express();
const PROJECT_ROOT = path.join(__dirname, '..');
const ASSET_VERSION = /^[0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.-]+)?$/.test(PANEL_VERSION) ? PANEL_VERSION : 'dev';
const sendApplicationShell = (_req, res) => {
  const template = fs.readFileSync(path.join(PROJECT_ROOT, 'index.html'), 'utf8');
  res.type('html').set('Cache-Control', 'no-store').send(template.replaceAll('__ASSET_VERSION__', ASSET_VERSION));
};
const PORT = process.env.PORT || 3000;
const HTTPS_PORT = process.env.HTTPS_PORT || 3443;
const BIND_HOST = process.env.BIND_HOST || '0.0.0.0';
const TRUST_PROXY = String(process.env.TRUST_PROXY || '').trim();
const TLS_TERMINATED_BY_PROXY = process.env.TLS_TERMINATED_BY_PROXY === 'true';
if (TRUST_PROXY) {
  const trustedProxy = /^\d+$/.test(TRUST_PROXY) ? Number(TRUST_PROXY) : TRUST_PROXY;
  app.set('trust proxy', trustedProxy);
}
const TLS_KEY_PATH = process.env.TLS_KEY_PATH;
const TLS_CERT_PATH = process.env.TLS_CERT_PATH;
const TLS_ENABLED = Boolean(TLS_KEY_PATH && TLS_CERT_PATH && fs.existsSync(TLS_KEY_PATH) && fs.existsSync(TLS_CERT_PATH));
function tlsSpkiSha256(certPath) {
  if (!certPath || !fs.existsSync(certPath)) return '';
  const certificate = new crypto.X509Certificate(fs.readFileSync(certPath));
  const digest = crypto.createHash('sha256').update(certificate.publicKey.export({ type: 'spki', format: 'der' })).digest('base64');
  return `sha256//${digest}`;
}
const AGENT_TLS_SPKI_SHA256 = String(process.env.AGENT_TLS_SPKI_SHA256 || '').trim() || (TLS_ENABLED ? tlsSpkiSha256(TLS_CERT_PATH) : '');
if ((process.env.REQUIRE_TLS === 'true' || process.env.NODE_ENV === 'production') && !TLS_ENABLED && !(TLS_TERMINATED_BY_PROXY && TRUST_PROXY)) {
  throw new Error('REQUIRE_TLS=true but TLS_KEY_PATH/TLS_CERT_PATH are not valid');
}
const server = TLS_ENABLED
  ? https.createServer({ key: fs.readFileSync(TLS_KEY_PATH), cert: fs.readFileSync(TLS_CERT_PATH) }, app)
  : http.createServer(app);
const redirectServer = TLS_ENABLED ? http.createServer((req, res) => {
  const host = (req.headers.host || 'localhost').replace(/:\d+$/, '');
  res.writeHead(308, { Location: `https://${host}:${HTTPS_PORT}${req.url}` });
  res.end();
}) : null;

// 上传目录
const UPLOAD_DIR = path.resolve(process.env.PANEL_UPLOAD_DIR || path.join(__dirname, '..', 'uploads'));
mkdirp.sync(UPLOAD_DIR);
let uploadDirectoryWritable = true;
try { fs.accessSync(UPLOAD_DIR, fs.constants.R_OK | fs.constants.W_OK); } catch { uploadDirectoryWritable = false; }
let databaseReady = false;
let databaseError = null;
let database = null;
let assetStore = null;
let hostRepository = null;
let credentialRepository = null;
let migrationMappingRepository = null;
let settingsRepository = null;
let resolveHostConnection = null;
let monitoringRepository = null;
let monitoringScheduler = null;
let alertingRepository = null;
let notificationWorker = null;
let softwareTaskRepository = null;
let softwareTaskWorker = null;
let transferRepository = null;
let transferCoordinator = null;
let aiConversationRepository = null;
let aiUsageRepository = null;
let sshSessionRepository = null;
let aiContextService = null;
let agentRepository = null;
let userRepository = null;
let userAccessService = null;
let hostAccessResolver = null;
let agentRouter = express.Router();
const aiProviderRegistry = createAIProviderRegistry();
function markDatabaseUnavailable(error) {
  databaseReady = false;
  databaseError = error;
  console.error('[DATABASE_RUNTIME_UNAVAILABLE]', JSON.stringify({ code: error?.code || 'DATABASE_UNAVAILABLE', operation: error?.operation || 'runtime' }));
}
async function probeDatabase() {
  if (!databaseReady || !database) return false;
  try { await database.get('SELECT 1 AS ready'); return true; }
  catch (error) { markDatabaseUnavailable(error); return false; }
}
const getProductionReadiness = () => evaluateProductionReadiness({ env: process.env, tlsEnabled: TLS_ENABLED, storageWritable: uploadDirectoryWritable, databaseReady });
const productionReadiness = getProductionReadiness();
if (!isCredentialStorageAvailable()) console.warn('PANEL_CREDENTIAL_ENCRYPTION_KEY is required for Host Credential storage.');
if (process.env.NODE_ENV === 'production') assertProductionConfiguration(productionReadiness);

const allowedOrigins = String(process.env.CORS_ORIGIN || '').split(',').map(value => value.trim()).filter(Boolean);
app.use(cors(allowedOrigins.length ? { origin: allowedOrigins } : { origin: false }));
app.use(express.json({ limit: '6mb' }));
if (TLS_TERMINATED_BY_PROXY) {
  app.use((req, res, next) => req.secure ? next() : res.status(426).json({ success: false, message: '生产环境仅允许 HTTPS 访问' }));
}
const cspConnectOrigins = allowedOrigins.map(origin => {
  try { return new URL(origin).origin; } catch { return ''; }
}).filter(Boolean).join(' ');
app.use((_req, res, next) => {
  res.setHeader('Content-Security-Policy', `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self' ws: wss: ${cspConnectOrigins}; img-src 'self' data: blob:; media-src 'self' blob:; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'`);
  res.setHeader('X-Content-Type-Options', 'nosniff');
  res.setHeader('Referrer-Policy', 'same-origin');
  res.setHeader('Permissions-Policy', 'camera=(), microphone=(), geolocation=()');
  res.setHeader('Cross-Origin-Opener-Policy', 'same-origin');
  if (TLS_ENABLED || _req.secure) res.setHeader('Strict-Transport-Security', 'max-age=31536000; includeSubDomains');
  next();
});
app.get('/', sendApplicationShell);
app.get('/index.html', sendApplicationShell);
app.use('/css', express.static(path.join(PROJECT_ROOT, 'css'), { dotfiles: 'deny' }));
app.use('/js', express.static(path.join(PROJECT_ROOT, 'js'), { dotfiles: 'deny' }));
app.use('/vendor/xterm', express.static(path.join(__dirname, 'node_modules', '@xterm', 'xterm'), { dotfiles: 'deny', immutable: true, maxAge: '7d' }));
app.use('/vendor/xterm-addon-fit', express.static(path.join(__dirname, 'node_modules', '@xterm', 'addon-fit'), { dotfiles: 'deny', immutable: true, maxAge: '7d' }));

const CONNECTION_TICKET_TTL = 15 * 60 * 1000;
const connectionTickets = createConnectionTicketStore(normalizeSshConfig, { ttlMs: CONNECTION_TICKET_TTL });
const issueConnectionTicket = (user, input, capability, metadata) => connectionTickets.issueWithMetadata(user, input, capability, metadata);
const getVerifiedConnection = (user, ticket, requested, capability) => connectionTickets.get(user, ticket, requested, capability);
setInterval(() => connectionTickets.prune(), 60 * 1000).unref();
const persistenceMiddleware = (req, res, next) => {
  if (databaseReady) return next();
  return res.status(503).json({ success: false, message: '配置数据暂不可用，请检查 SQLite 数据库', code: 'PERSISTENCE_FAILED' });
};
const persistenceRouter = express.Router();

// ==================== 工具函数 ====================

/** 安全路径校验：确保不会逃出 UPLOAD_DIR */
function safePath(subDir) {
  const cleaned = (subDir || '')
    .replace(/\\/g, '/')
    .replace(/\.\./g, '')
    .replace(/[^a-zA-Z0-9_\-./\u4e00-\u9fff]/g, '');

  const fullPath = path.resolve(UPLOAD_DIR, cleaned);

  // 确保解析后的路径仍在 UPLOAD_DIR 内
  const root = path.resolve(UPLOAD_DIR);
  const relative = path.relative(root, fullPath);
  if (relative.startsWith('..') || path.isAbsolute(relative)) {
    return UPLOAD_DIR;
  }
  return fullPath;
}

// ==================== 1. 健康检查 ====================
app.get('/api/health', (req, res) => {
  res.setHeader('Cache-Control', 'no-store');
  res.json({
    status: 'ok',
    time: new Date().toISOString(),
    uptime: process.uptime(),
    version: PANEL_VERSION,
  });
});

app.get('/api/ready', async (_req, res) => {
  res.setHeader('Cache-Control', 'no-store');
  await probeDatabase();
  const readiness = getProductionReadiness();
  res.status(readiness.blockers ? 503 : 200).json({ status: readiness.status, credentialStorage: readiness.credentialStorage, database: { ready: databaseReady, code: databaseError?.code || undefined }, transferStorage: { ready: uploadDirectoryWritable }, version: PANEL_VERSION, time: new Date().toISOString() });
});

app.use('/api/auth', createAuthRouter({ getUserAccessService: () => userAccessService }));
app.use('/api', (req, res, next) => {
  if (!req.path.startsWith('/agents/')) return next();
  if (!databaseReady) return res.status(503).json({ success: false, message: 'Agent service is unavailable', code: 'PERSISTENCE_FAILED' });
  return agentRateLimit(req, res, error => error ? next(error) : agentRouter(req, res, next));
});
app.use('/api', authMiddleware, auditLogger);
app.use('/api', createHostAccessMiddleware(() => hostAccessResolver));
app.get('/api/ssh/sessions', persistenceMiddleware, async (req, res) => {
  try { const result = await sshSessionRepository.list({ page: req.query.page, pageSize: req.query.pageSize, hostId: req.query.hostId, panelUsername: req.user.username }); res.json({ success: true, ...result }); }
  catch (error) { res.status(500).json({ success: false, message: error.message, code: error.code || 'SESSION_HISTORY_FAILED' }); }
});
app.use('/api', persistenceMiddleware, persistenceRouter);
app.use('/api', createFileRouter({ safePath, uploadDir: UPLOAD_DIR }));
app.use('/api', createUploadRouter({ uploadDir: UPLOAD_DIR, safePath, getVerifiedConnection, getHost: hostId => hostRepository?.get(hostId), getAgent: hostId => agentRepository?.publicForHost(hostId), agentChannels, agentFileTransfer, getTransfers: () => transferRepository, getTransferCoordinator: () => transferCoordinator }));
app.use('/api', createSoftwareRouter({ getVerifiedConnection }));
app.post('/api/ai/chat', aiRateLimit, aiConcurrencyLimit, createAiStreamRouter({ getContextService: () => aiContextService, getConversations: () => aiConversationRepository, getUsage: () => aiUsageRepository, getHostAccessResolver: () => hostAccessResolver }));
app.post('/api/ws-ticket', (req, res) => res.json({ success: true, ticket: issueWsTicket(req.user) }));

// ==================== 2. SSH 连接测试 ====================
function testSSHConnection({ host, port, username, password, privateKey, platform }) {
  return new Promise((resolve) => {
    let normalized;
    try { normalized = normalizeSshConfig({ host, port, username, password, privateKey }); }
    catch (error) { return resolve({ success: false, message: error.message }); }
    const conn = new SSHClient(); const startedAt = Date.now();
    let settled = false;
    const privateAddressHint = () => {
      const value = String(normalized.host || '').replace(/^\[|\]$/g, '');
      const privateIpv4 = /^(10\.|192\.168\.|172\.(1[6-9]|2\d|3[01])\.)/.test(value);
      return privateIpv4 ? ' 目标为私网地址，当前面板服务器可能无法直接访问。可使用公网 IP、端口映射、VPN 或 Agent 接入。' : '';
    };
    const finish = result => { if (settled) return; settled = true; clearTimeout(timeout); conn.end(); resolve({ ...result, latencyMs: Date.now() - startedAt }); };
    const timeout = setTimeout(() => finish({ success: false, message: `连接超时（10秒）${privateAddressHint()}` }), 10000);
    conn.on('ready', () => {
      // The probe is fixed and bounded: it verifies a usable remote shell without accepting user commands.
      const probeCommand = String(platform || '').toLowerCase() === 'windows' ? 'ver' : 'uname -s';
      conn.exec(probeCommand, (error, stream) => {
        if (error) return finish({ success: false, message: `SSH 基础环境探测失败: ${error.message}` });
        let output = '';
        stream.on('data', chunk => { if (Buffer.byteLength(output) < 256) output += String(chunk).slice(0, 256); });
        stream.stderr?.on('data', chunk => { if (Buffer.byteLength(output) < 256) output += String(chunk).slice(0, 256); });
        stream.on('close', (code, signal) => {
          if (Number.isInteger(code) && code !== 0) return finish({ success: false, message: 'SSH 基础环境探测失败' });
          finish({ success: true, message: `SSH 连接成功 → ${normalized.username}@${normalized.host}:${normalized.port}`, detectedOs: output.trim().slice(0, 128) || undefined });
        });
        stream.on('error', streamError => finish({ success: false, message: `SSH 基础环境探测失败: ${streamError.message}` }));
      });
    });
    conn.on('error', err => finish({ success: false, message: `连接失败: ${err.message}${/ENETUNREACH|EHOSTUNREACH|ETIMEDOUT|ECONNREFUSED/i.test(String(err.code || err.message)) ? privateAddressHint() : ''}` }));
    try {
      const connectConfig = { ...normalized, readyTimeout: 10000 };
      conn.connect(connectConfig);
    } catch (error) { finish({ success: false, message: `连接失败: ${error.message}` }); }
  });
}

async function testManagedConnection(input = {}) {
  if (String(input.platform || '').toLowerCase() !== 'windows') return testSSHConnection(input);
  try {
    const desktop = readRemoteDesktopConfig(process.env);
    if (!desktop.enabled) throw new Error('Windows host testing requires the remote desktop gateway');
    return probeRemoteDesktopTarget({ host: input.host, port: input.desktopPort || 3389, protocol: 'rdp' });
  } catch (error) { return { success: false, message: error.message }; }
}

app.post('/api/test-connection', connectionRateLimit, async (req, res) => {
  const hostId = String(req.body?.hostId || '');
  if (!hostId) return res.status(400).json({ success: false, message: '必须使用已保存的主机进行连接测试', code: 'HOST_ID_REQUIRED' });
  try {
    const host = await hostRepository.get(hostId);
    if (!host) return res.status(404).json({ success: false, message: 'Host does not exist', code: 'HOST_NOT_FOUND' });
    const input = await resolveHostConnection(hostId, 'connection-test');
    const result = await testManagedConnection(input);
    if (!result.success) return res.status(502).json(result);
    const issued = issueConnectionTicket(req.user, input, host.os === 'windows' ? 'rdp' : 'ssh', { hostId, purpose: 'terminal' });
    res.json({ ...result, hostId, connectionTicket: issued.ticket, connectionTicketExpiresAt: issued.expiresAt });
  } catch (error) { res.status(400).json({ success: false, message: error.message, code: 'HOST_CONNECTION_ERROR' }); }
});

app.post('/api/test-connections', batchConnectionRateLimit, batchConnectionConcurrencyLimit, async (req, res) => {
  const hostIds = Array.isArray(req.body?.hostIds) ? req.body.hostIds.slice(0, 50).map(String) : [];
  if (!hostIds.length) return res.status(400).json({ success: false, message: '至少提供一个主机 ID' });
  const results = [];
  let cursor = 0;
  const worker = async () => {
    while (cursor < hostIds.length) {
      const index = cursor++;
      const hostId = hostIds[index];
      const host = await hostRepository.get(hostId);
      if (!host) { results[index] = { hostId, success: false, message: 'Host does not exist' }; continue; }
      let item;
      try {
        const connection = await resolveHostConnection(hostId, 'connection-test');
        const result = await testManagedConnection(connection);
        item = { hostId, name: host.name, ...result };
        if (result.success) {
          const issued = issueConnectionTicket(req.user, connection, host.os === 'windows' ? 'rdp' : 'ssh', { hostId, purpose: 'terminal' });
          item.connectionTicket = issued.ticket;
          item.connectionTicketExpiresAt = issued.expiresAt;
        }
      } catch (error) { item = { hostId, name: host.name, success: false, message: error.message }; }
      results[index] = item;
    }
  };
  await Promise.all(Array.from({ length: Math.min(4, hostIds.length) }, worker));
  res.json({ success: true, results });
});

// ==================== 3. 文件上传 ====================
const storage = new AggregateDiskStorage({
  maxBytes: 10 * 1024 * 1024 * 1024,
  destination: (req, file, cb) => {
    const subDir = req.body.targetDir || '';
    if (String(subDir).includes('\0') || String(subDir).replace(/\\/g, '/').split('/').includes('..')) return cb(new Error('上传目录路径无效'));
    const fullDir = safePath(subDir);
    mkdirp.sync(fullDir);
    cb(null, fullDir);
  },
  filename: (req, file, cb) => {
    try {
      validateUploadContentType(file.mimetype);
      cb(null, `${Date.now()}_${safeUploadFileName(file.originalname)}`);
    } catch (error) { cb(error); }
  },
});

const upload = multer({
  storage,
  limits: { fileSize: 5 * 1024 * 1024 * 1024, files: 50, parts: 100 }, // 5GB/file
});
const localUploadMiddleware = (req, res, next) => upload.array('files', 50)(req, res, error => {
  if (error) (req.files || []).forEach(file => fs.unlink(file.path, () => {}));
  next(error);
});

function hashFile(file) {
  return new Promise((resolve, reject) => {
    const hash = crypto.createHash('sha256'); const input = fs.createReadStream(file);
    input.on('error', reject); input.on('data', chunk => hash.update(chunk)); input.on('end', () => resolve(hash.digest('hex')));
  });
}

app.post('/api/upload', uploadRateLimit, localUploadMiddleware, async (req, res) => {
  const totalBytes = (req.files || []).reduce((sum, file) => sum + file.size, 0);
  if (totalBytes > 10 * 1024 * 1024 * 1024) {
    (req.files || []).forEach(file => fs.unlink(file.path, () => {}));
    return res.status(413).json({ success: false, message: '单次上传总大小不能超过 10GB' });
  }
  if (!req.files || req.files.length === 0) {
    return res.status(400).json({ success: false, message: '没有收到文件' });
  }

  const targetDir = sanitizeUploadDir(req.body.targetDir || '');
  let transferTaskIds = [];
  try { transferTaskIds = JSON.parse(String(req.body.transferTaskIds || '[]')); } catch { return res.status(400).json({ success: false, message: 'Transfer task IDs are invalid', code: 'TRANSFER_TASK_IDS_INVALID' }); }
  if (transferTaskIds.length && transferTaskIds.length !== req.files.length) return res.status(400).json({ success: false, message: 'Transfer task count does not match uploaded files', code: 'TRANSFER_TASK_IDS_INVALID' });
  try {
    const results = await Promise.all(req.files.map(async (file, index) => {
      const taskId = String(transferTaskIds[index] || ''); const checksum = await hashFile(file.path);
      if (taskId && transferRepository) {
        const task = await transferRepository.get(taskId);
        if (!task || task.type !== 'local_upload' || task.totalBytes !== file.size || task.fileName !== file.originalname) throw Object.assign(new Error('Transfer task does not match uploaded file'), { code: 'TRANSFER_TASK_MISMATCH' });
        assertTransferTaskOwner(req.user, task);
        await transferRepository.start(task.id, 'verifying');
        await transferRepository.updateProgress(task.id, { transferredBytes: file.size, phase: 'verifying' });
        await transferRepository.finish(task.id, { status: 'success', transferredBytes: file.size, checksumActual: checksum });
      }
      return { originalName: file.originalname, savedName: file.filename, size: file.size, path: file.path, url: `/uploads/${[targetDir, file.filename].filter(Boolean).join('/')}`, transferTaskId: taskId || undefined, checksumAlgorithm: 'sha256', checksumActual: checksum };
    }));
    res.json({ success: true, files: results, count: results.length });
  } catch (error) {
    for (const taskId of transferTaskIds) if (transferRepository && taskId) {
      const task = await transferRepository.get(taskId).catch(() => null);
      if (task) { try { assertTransferTaskOwner(req.user, task); await transferRepository.finish(taskId, { status: 'failed', errorCode: error.code || 'TRANSFER_LOCAL_UPLOAD_FAILED', errorMessage: error.message }); } catch {} }
    }
    res.status(error.code === 'HOST_ACCESS_DENIED' ? 403 : error.code === 'TRANSFER_TASK_MISMATCH' ? 409 : 500).json({ success: false, message: error.message, code: error.code || 'TRANSFER_LOCAL_UPLOAD_FAILED' });
  }
});

// ==================== 4. STS Token（OSS 临时凭证） ====================
app.get('/api/sts-token', (req, res) => {
  // 只返回外部 STS 服务签发的短期凭证；长期云密钥不得进入响应。

  if (!process.env.ALIYUN_STS_ACCESS_KEY_ID || !process.env.ALIYUN_STS_ACCESS_KEY_SECRET || !process.env.ALIYUN_STS_SECURITY_TOKEN || !process.env.ALIYUN_OSS_BUCKET || !process.env.ALIYUN_OSS_REGION) {
    return res.status(503).json({ success: false, message: 'OSS 短期 STS 凭据或 bucket 未配置' });
  }
  const expiration = process.env.ALIYUN_STS_EXPIRES_AT || '';
  if (!expiration || Number.isNaN(Date.parse(expiration)) || Date.parse(expiration) <= Date.now() + 60 * 1000) {
    return res.status(503).json({ success: false, message: 'OSS STS 凭据已过期或缺少有效过期时间' });
  }
  res.json({
    accessKeyId: process.env.ALIYUN_STS_ACCESS_KEY_ID,
    accessKeySecret: process.env.ALIYUN_STS_ACCESS_KEY_SECRET,
    securityToken: process.env.ALIYUN_STS_SECURITY_TOKEN,
    expiration,
    region: process.env.ALIYUN_OSS_REGION,
    bucket: process.env.ALIYUN_OSS_BUCKET,
    message: '请配置真实的 STS 凭证获取逻辑',
  });
});

function requireAdminRoute(req, res, next) { return req.user?.role === 'admin' ? next() : res.status(403).json({ success: false, message: '仅管理员可访问', code: 'ADMIN_REQUIRED' }); }

app.get('/api/logs', requireAdminRoute, (req, res) => {
  const pageSize = req.query.pageSize || req.query.limit || 20;
  res.json({ success: true, ...readLogs(req.query.type, req.query.result, req.query.page, pageSize) });
});

app.get('/api/admin/overview', requireAdminRoute, (req, res) => {
  const audit = readLogs('', '', 1, 1);
  res.json({
    success: true,
    ...buildAdminOverview({
      username: req.user.username,
      version: PANEL_VERSION,
      uptimeSeconds: process.uptime(),
      passwordChangeEnabled: Boolean(process.env.PANEL_AUTH_FILE),
      audit,
      readiness: getProductionReadiness(),
    }),
  });
});

app.get('/api/remote-desktop/config', (_req, res) => {
  try {
    const config = readRemoteDesktopConfig(process.env);
    res.json({ success: true, enabled: config.enabled, provider: config.provider, protocol: config.protocol });
  } catch (error) { res.status(503).json({ success: false, message: error.message }); }
});

app.post('/api/remote-desktop/launch', async (req, res) => {
  try {
    const config = readRemoteDesktopConfig(process.env);
    const requestedProtocol = String(req.body?.protocol || config.protocol).toLowerCase();
    const hostId = String(req.body?.hostId || '');
    const savedHost = hostId ? await hostRepository?.get(hostId) : null;
    if (savedHost?.connectionMode === 'agent') {
      const agent = await agentRepository?.publicForHost(savedHost.id);
      if (!agent || !agentChannels.online(agent.agentId)) throw new Error('Agent 运维通道离线');
      const credential = await credentialRepository?.getInternal(savedHost.credentialId);
      const password = decryptCredentialSecret(credential?.encryptedPassword, process.env);
      if (!credential || !password) throw new Error('请先为 Agent 主机配置远程桌面用户名和密码');
      const protocol = savedHost.os === 'windows' ? 'rdp' : 'vnc';
      const targetPort = protocol === 'rdp' ? savedHost.rdpPort : 5900;
      const relay = await agentTcpRelay.open({ agentId: agent.agentId, hostId: savedHost.id, userId: req.user?.id || req.user?.username, purpose: protocol }, targetPort);
      const url = buildRemoteDesktopLaunch(config, { host: relay.host, username: credential.username, password, protocol, port: relay.port }, req.user);
      writeAudit(req, 'POST /api/remote-desktop/launch', savedHost.id, 'success');
      return res.json({ success: true, url, provider: config.provider, protocol, relayExpiresInMs: 120000 });
    }
    const requiredCapability = requestedProtocol === 'rdp' ? 'rdp' : 'ssh';
    const requestedTarget = { hostId: req.body?.hostId, purpose: 'remote-desktop' };
    if (requiredCapability === 'rdp') requestedTarget.desktopPort = req.body?.desktopPort;
    const verified = getVerifiedConnection(req.user, req.body?.connectionTicket, requestedTarget, requiredCapability);
    const url = buildRemoteDesktopLaunch(config, {
      host: verified.host,
      username: verified.username,
      password: verified.password,
      protocol: requestedProtocol,
      port: requiredCapability === 'rdp' ? verified.desktopPort : verified.port,
    }, req.user);
    writeAudit(req, 'POST /api/remote-desktop/launch', `${verified.username}@${verified.host}`, 'success');
    res.json({ success: true, url, provider: config.provider, protocol: req.body?.protocol || config.protocol });
  } catch (error) {
    writeAudit(req, 'POST /api/remote-desktop/launch', req.body?.host || '-', 'failed');
    res.status(400).json({ success: false, message: error.message });
  }
});

app.post('/api/server-stats', monitorRateLimit, monitorConcurrencyLimit, async (req, res) => {
  let { hostId, platform = 'linux', monitorBackend = 'auto', connectionTicket } = req.body || {};
  if (!['auto', 'prometheus', 'ssh'].includes(String(monitorBackend))) return res.status(400).json({ success: false, message: '监控后端无效' });
  let prometheusConfig;
  try { prometheusConfig = readPrometheusConfig(process.env); }
  catch (error) { return res.status(503).json({ success: false, message: error.message }); }
  let verified;
  try { verified = getVerifiedConnection(req.user, connectionTicket, { hostId, purpose: 'monitor' }, 'ssh'); }
  catch (error) { return res.status(403).json({ success: false, message: error.message }); }
  platform = verified.platform || platform;
  monitorBackend = verified.monitorBackend || monitorBackend;
  if (monitorBackend === 'none') return res.status(409).json({ success: false, code: 'MONITOR_NOT_ENABLED', message: '该主机未启用监控' });
  const targetHost = verified.host;
  if (monitorBackend !== 'ssh' && prometheusConfig.enabled) {
    try { return res.json(normalizeMonitoringSample(await collectPrometheusStats(targetHost, prometheusConfig, undefined, platform), { hostId, source: platform === 'windows' ? 'prometheus-windows' : 'prometheus' })); }
    catch (error) {
      if (monitorBackend === 'prometheus' || !prometheusConfig.fallbackToSsh) return res.status(502).json({ success: false, message: `Prometheus 采集失败: ${error.message}` });
    }
  }
  if (monitorBackend === 'prometheus' && !prometheusConfig.enabled) return res.status(503).json({ success: false, message: 'Prometheus 监控未配置' });
  let normalized;
  try { normalized = normalizeSshConfig(verified); }
  catch (error) { return res.status(400).json({ success: false, message: error.message }); }
  const conn = new SSHClient();
  let finished = false;
  const finish = (status, payload) => { if (!finished) { finished = true; clearTimeout(timeout); conn.end(); res.status(status).json(payload); } };
  const timeout = setTimeout(() => finish(408, { success: false, message: '监控连接超时' }), 15000);
  const monitorCommand = monitorCommandForPlatform(platform);
  conn.on('ready', () => conn.exec(monitorCommand, (error, stream) => {
    if (error) return finish(500, { success: false, message: error.message });
    let output = '';
    stream.on('data', chunk => { output += chunk; });
    stream.on('error', error => finish(502, { success: false, message: `监控命令失败: ${error.message}` }));
    stream.on('close', (code, signal) => { if (code !== 0 && !output) return finish(502, { success: false, message: `监控命令失败${signal ? ` (${signal})` : ''}` }); finish(200, normalizeMonitoringSample({ ...parseMonitorOutput(output), sampledAt: new Date().toISOString() }, { hostId, source: platform === 'windows' ? 'ssh-windows' : 'ssh' })); });
  }));
  conn.on('error', error => finish(500, { success: false, message: error.message }));
  conn.connect({ ...normalized, readyTimeout: 15000 });
});

// ==================== 5. Web Shell (WebSocket + SSH) ====================
const wss = new WebSocketServer({ noServer: true, maxPayload: 64 * 1024 });
const agentWss = new WebSocketServer({ noServer: true, maxPayload: 128 * 1024 });

agentWss.on('connection', async (ws, request) => {
  const params = new URL(request.url, 'http://localhost').searchParams;
  const agentId = String(params.get('agentId') || '');
  const token = String(request.headers.authorization || '').replace(/^Agent\s+/i, '').trim();
  try {
    if (!agentRepository) throw new Error('Agent service is unavailable');
    const identity = await agentRepository.authenticate(agentId, token);
    const host = await hostRepository?.get(identity.hostId);
    if (!host || !host.enabled || host.connectionMode !== 'agent') throw Object.assign(new Error('Agent Host is unavailable'), { code: 'AGENT_HOST_UNAVAILABLE' });
    ws._agentId = agentId;
    ws._agentHostId = identity.hostId;
    agentChannels.attach(agentId, ws);
    ws._agentAlive = true;
    const channelHeartbeat = setInterval(() => {
      if (!ws._agentAlive) return ws.terminate();
      ws._agentAlive = false;
      if (ws.readyState === 1) ws.send(JSON.stringify({ type: 'agent.ping' }));
    }, 30000);
    channelHeartbeat.unref?.();
    ws.send(JSON.stringify({ type: 'agent.connected', hostId: identity.hostId, agentId }));
    ws.on('message', async data => {
      let message;
      try { message = JSON.parse(data.toString()); } catch { return; }
      if (!message || typeof message !== 'object') return;
      if (message.type === 'agent.pong') { ws._agentAlive = true; return; }
      if (message.type === 'heartbeat') {
        try {
          const status = await agentRepository.heartbeat(agentId, { version: message.version, identity: message.identity, metrics: message.metrics });
          if (message.metrics && monitoringRepository) await monitoringRepository.insertSample(identity.hostId, { ...message.metrics, collectorType: 'agent', collectedAt: new Date().toISOString() });
          ws.send(JSON.stringify({ type: 'heartbeat.ack', lastHeartbeat: status.lastHeartbeat }));
        } catch (error) { ws.send(JSON.stringify({ type: 'agent.error', message: error.message })); }
        return;
      }
      // The panel owns browser sessions; Agent messages are routed by session ID.
      let agentSession = null;
      try { agentSession = agentSessionManager.assert({ sessionId: message.sessionId, agentId, hostId: identity.hostId, purpose: 'shell' }); } catch { agentSession = null; }
      const session = agentSession?.resource;
      if (session && session.readyState === 1) {
        const type = message.type === 'shell.output' ? 'output' : message.type === 'shell.opened' ? 'connected' : message.type === 'shell.closed' ? 'closed' : message.type === 'shell.error' ? 'error' : '';
        if (type) {
          session.send(JSON.stringify({ type, data: message.data || '', message: message.message || (type === 'connected' ? 'Agent WebShell 已连接' : '') }));
          if (type === 'closed' || type === 'error') session._cleanupTerminalSession?.(`Agent Shell ${type}`);
        }
      }
      agentTcpRelay.route(agentId, message);
      agentFileTransfer.route(agentId, message);
    });
    const closeAgentSessions = () => {
      clearInterval(channelHeartbeat);
      if (agentChannels.get(agentId) !== ws) return;
      agentFileTransfer.detach(agentId);
      agentTcpRelay.detach(agentId);
      agentChannels.detach(agentId, ws);
      for (const session of agentSessionManager.detachAgent(agentId)) {
        if (session.purpose !== 'shell') continue;
        const browser = session.resource;
        if (!browser) continue;
        browser._agentSessionId = '';
        if (browser.readyState === 1) browser.send(JSON.stringify({ type: 'closed', message: 'Agent 运维通道已断开' }));
      }
    };
    ws.on('close', closeAgentSessions);
    ws.on('error', closeAgentSessions);
  } catch (error) { ws.close(1008, error.code || 'Agent unauthorized'); }
});

wss.on('connection', (ws, request) => {
  let sessionIdentity;
  try {
    const ticket = new URL(request.url, 'http://localhost').searchParams.get('ticket');
    const identity = consumeWsTicket(ticket);
    sessionIdentity = identity;
    const key = identity.username || request.socket.remoteAddress || 'unknown';
    const active = activeTerminalSessions.get(key) || 0;
    if (active >= MAX_TERMINAL_SESSIONS_PER_USER) {
      ws.close(1008, 'Too many terminal sessions');
      return;
    }
    activeTerminalSessions.set(key, active + 1);
    ws._sessionKey = key;
  } catch {
    ws.close(1008, 'Unauthorized');
    return;
  }
  console.log('[Terminal] 新连接');

  let sshConn = null;
  let sshStream = null;
  let alive = true;
  let initialized = false;

  const queueSessionHistory = callback => {
    if (!ws._sessionHistoryQueue) return;
    ws._sessionHistoryQueue = ws._sessionHistoryQueue.then(created => {
      if (!created) return false;
      return Promise.resolve(callback()).then(() => true).catch(error => {
        console.warn('[SSH_SESSION_HISTORY_WRITE_FAILED]', error.message);
        return true;
      });
    });
  };

  // 心跳检测
  const heartbeat = setInterval(() => {
    if (!alive) {
      console.log('[Terminal] 心跳超时，关闭连接');
      cleanupSession('heartbeat timeout');
      ws.terminate();
      return;
    }
    alive = false;
    // 服务端不主动 ping，依赖客户端 ping
  }, 60000);
  let cleanedUp = false;
  const cleanupSession = (reason = 'closed') => {
    if (cleanedUp) return;
    cleanedUp = true;
    clearInterval(heartbeat);
    try { sshStream?.destroy?.(); sshStream?.close?.(); } catch (error) { console.warn('[Terminal] stream cleanup failed', error.message); }
    try { sshConn?.end?.(); sshConn?.destroy?.(); } catch (error) { console.warn('[Terminal] SSH cleanup failed', error.message); }
    const sessionKey = ws._sessionKey;
    const active = Math.max(0, (activeTerminalSessions.get(sessionKey) || 1) - 1);
    if (active) activeTerminalSessions.set(sessionKey, active); else activeTerminalSessions.delete(sessionKey);
    if (ws._hostId) {
      const hostSessions = Math.max(0, (activeTerminalHostSessions.get(ws._hostId) || 1) - 1);
      if (hostSessions) activeTerminalHostSessions.set(ws._hostId, hostSessions); else activeTerminalHostSessions.delete(ws._hostId);
      ws._hostId = '';
    }
    if (ws._agentSessionId) {
      agentChannels.send(ws._agentId, { type: 'shell.close', sessionId: ws._agentSessionId });
      agentSessionManager.close(ws._agentSessionId);
      ws._agentSessionId = '';
    }
    sshStream = null; sshConn = null;
    if (ws._sessionHistoryId) {
      const sessionId = ws._sessionHistoryId;
      const failed = /^Invalid|^SSH connection failed|^SSH shell failed|^SSH connection closed/i.test(reason);
      const connectedAt = ws._sessionConnectedAt || Date.now();
      queueSessionHistory(() => sshSessionRepository.finish(sessionId, { result: failed ? 'failed' : 'disconnected', durationSeconds: Math.floor((Date.now() - connectedAt) / 1000), disconnectReason: reason }));
      ws._sessionHistoryId = '';
    }
    if (reason !== 'closed' && ws.readyState === 1) ws.close(1011, reason);
  };
  ws._cleanupTerminalSession = cleanupSession;

  ws.on('message', async (data) => {
    alive = true;

    try {
      const msg = JSON.parse(data.toString());

      // 心跳响应
      if (msg.type === 'ping') {
        ws.send(JSON.stringify({ type: 'pong' }));
        return;
      }

      // 初始化 SSH
      if (msg.type === 'init') {
        if (initialized) { ws.send(JSON.stringify({ type: 'error', message: '此 WebShell 会话已初始化' })); return; }
        initialized = true;
        const { hostId, connectionTicket } = msg;
        let config;
        try {
          if (!sshSessionRepository) throw new Error('WebShell session history is unavailable');
          if (!hostId) throw new Error('WebShell requires a saved Host');
          await hostAccessResolver?.assertAccess(sessionIdentity, String(hostId));
          const savedHost = await hostRepository?.get(String(hostId));
          if (savedHost?.connectionMode === 'agent') {
            const agent = await agentRepository?.publicForHost(savedHost.id);
            if (!agent || !agentChannels.online(agent.agentId)) throw new Error('Agent 运维通道离线，请确认目标机 Agent 服务正在运行');
            const sessionId = crypto.randomUUID();
            ws._hostId = savedHost.id; ws._agentId = agent.agentId; ws._agentSessionId = sessionId;
            activeTerminalHostSessions.set(savedHost.id, (activeTerminalHostSessions.get(savedHost.id) || 0) + 1);
            agentSessionManager.create({ sessionId, agentId: agent.agentId, hostId: savedHost.id, userId: sessionIdentity.id || sessionIdentity.username, purpose: 'shell', resource: ws });
            ws._sessionHistoryId = crypto.randomUUID();
            ws._sessionConnectedAt = Date.now();
            ws._sessionHistoryQueue = sshSessionRepository.create({ id: ws._sessionHistoryId, userId: sessionIdentity.username, panelUsername: sessionIdentity.username, username: 'agent', hostId: savedHost.id, hostSnapshot: { name: savedHost.name || '', address: savedHost.address, os: savedHost.os || 'linux', environment: savedHost.environment || '', monitorType: 'agent', sshPort: 0 } }).then(() => sshSessionRepository.markConnected(ws._sessionHistoryId)).then(() => true).catch(error => {
              console.warn('[SSH_SESSION_HISTORY_CREATE_FAILED]', error.message);
              return false;
            });
            writeAuditEntry(request.socket.remoteAddress, 'WS /terminal', savedHost.id, 'success', { module: 'terminal', action: 'agent.shell.open', hostId: savedHost.id, username: sessionIdentity.username });
            if (!agentChannels.send(agent.agentId, { type: 'shell.open', sessionId, cols: 120, rows: 30 })) throw new Error('Agent 运维通道不可用');
            return;
          }
          config = getVerifiedConnection(sessionIdentity, connectionTicket, { hostId, purpose: 'terminal' }, 'ssh');
          if (config.hostId) { ws._hostId = config.hostId; activeTerminalHostSessions.set(config.hostId, (activeTerminalHostSessions.get(config.hostId) || 0) + 1); }
        } catch (error) {
          if (ws.readyState === 1) ws.send(JSON.stringify({ type: 'error', message: error.message }));
          cleanupSession('Invalid SSH configuration');
          return;
        }
        const targetHost = config.host;
        const targetPort = config.port;
        const targetUser = config.username;
        ws._sessionHistoryId = crypto.randomUUID();
        ws._sessionHistoryQueue = sshSessionRepository.create({ id: ws._sessionHistoryId, userId: sessionIdentity.username, panelUsername: sessionIdentity.username, username: targetUser, hostId: config.hostId, hostSnapshot: { name: config.name || '', address: targetHost, os: config.platform || 'linux', environment: config.environment || '', monitorType: config.monitorBackend || '', sshPort: targetPort } }).then(() => true).catch(error => {
          console.warn('[SSH_SESSION_HISTORY_CREATE_FAILED]', error.message);
          return false;
        });

        sshConn = new SSHClient();

        sshConn.on('ready', () => {
          ws._sessionConnectedAt = Date.now();
          const sessionId = ws._sessionHistoryId;
          if (sessionId) queueSessionHistory(() => sshSessionRepository.markConnected(sessionId));
          writeAuditEntry(request.socket.remoteAddress, 'WS /terminal', `${targetUser}@${targetHost}:${targetPort}`, 'success');
          sshConn.shell({ term: 'xterm-256color', cols: 120, rows: 30 }, (err, stream) => {
            if (err) {
              if (ws.readyState === 1) ws.send(JSON.stringify({ type: 'error', message: err.message }));
              cleanupSession('SSH shell failed');
              if (ws.readyState === 1) ws.close(1011, 'SSH shell failed');
              return;
            }
            sshStream = stream;
            if (ws.readyState === 1) ws.send(JSON.stringify({ type: 'connected', message: 'SSH 已连接' }));

            stream.on('data', (chunk) => {
              if (ws.readyState === 1) {
                ws.send(JSON.stringify({ type: 'output', data: chunk.toString() }));
              }
            });

            stream.stderr.on('data', (chunk) => {
              if (ws.readyState === 1) {
                ws.send(JSON.stringify({ type: 'output', data: chunk.toString() }));
              }
            });

            stream.on('close', () => {
              if (ws.readyState === 1) {
                ws.send(JSON.stringify({ type: 'closed', message: 'Shell 会话结束' }));
                ws.close(1000, 'SSH shell closed');
              }
              cleanupSession('SSH shell closed');
            });
          });
        });

        sshConn.on('error', (err) => {
          writeAuditEntry(request.socket.remoteAddress, 'WS /terminal', `${targetUser}@${targetHost}:${targetPort}`, 'failed');
          console.error('[Terminal] SSH 错误:', err.message);
          if (ws.readyState === 1) ws.send(JSON.stringify({ type: 'error', message: `SSH: ${err.message}` }));
          cleanupSession('SSH connection failed');
        });

        sshConn.on('close', () => {
          if (ws.readyState === 1) {
            ws.send(JSON.stringify({ type: 'closed', message: 'SSH 连接已断开' }));
          }
          cleanupSession('SSH connection closed');
        });

        sshConn.connect({ ...config, keepaliveInterval: 15000, keepaliveCountMax: 3 });
      }

      // 用户输入
      if (msg.type === 'input' && ws._agentSessionId) {
        if (typeof msg.data !== 'string' || msg.data.length > 16384) return;
        agentChannels.send(ws._agentId, { type: 'shell.input', sessionId: ws._agentSessionId, data: msg.data });
      } else if (msg.type === 'input' && sshStream) {
        if (typeof msg.data !== 'string' || msg.data.length > 16384) return;
        sshStream.write(msg.data);
      }

      // 调整窗口大小
      if (msg.type === 'resize' && ws._agentSessionId) {
        const rows = Number(msg.rows); const cols = Number(msg.cols);
        if (!Number.isInteger(rows) || !Number.isInteger(cols) || rows < 5 || rows > 300 || cols < 20 || cols > 500) return;
        agentChannels.send(ws._agentId, { type: 'shell.resize', sessionId: ws._agentSessionId, cols, rows });
      } else if (msg.type === 'resize' && sshStream) {
        const rows = Number(msg.rows); const cols = Number(msg.cols);
        if (!Number.isInteger(rows) || !Number.isInteger(cols) || rows < 5 || rows > 300 || cols < 20 || cols > 500) return;
        sshStream.setWindow(rows, cols, 0, 0);
      }

    } catch (err) {
      console.error('[Terminal] 解析错误:', err);
    }
  });

  ws.on('close', () => {
    console.log('[Terminal] 连接关闭');
    cleanupSession('closed');
  });

  ws.on('error', (err) => {
    console.error('[Terminal] WS 错误:', err.message);
    cleanupSession('WebSocket error');
  });
});

// 静态文件
app.use((error, req, res, next) => {
  console.error('[API]', error.message);
  if (res.headersSent) return next(error);
  const status = ['LIMIT_FILE_SIZE', 'LIMIT_FILE_COUNT', 'LIMIT_PART_COUNT', 'LIMIT_UNEXPECTED_FILE', 'LIMIT_TOTAL_SIZE'].includes(error.code) ? 413 : 500;
  res.status(status).json({ success: false, message: status === 413 ? '文件超过大小限制' : '服务器错误', code: error.code || 'INTERNAL_ERROR' });
});

const softwareInstallerWss = attachSoftwareInstaller({ consumeWsTicket, writeAuditEntry, getVerifiedConnection });

server.on('upgrade', (request, socket, head) => {
  let pathname;
  try { pathname = new URL(request.url, 'http://localhost').pathname; } catch { socket.destroy(); return; }
  const target = pathname === '/ws/terminal' ? wss : pathname === '/ws/agent' ? agentWss : pathname === '/ws/software-install' ? softwareInstallerWss : null;
  if (!target) { socket.destroy(); return; }
  target.handleUpgrade(request, socket, head, ws => target.emit('connection', ws, request));
});

// ==================== 启动 ====================
async function initializePersistence() {
  try {
    database = await initDatabase();
    assetStore = createAssetRepository(database);
    hostRepository = createHostRepository(database);
    credentialRepository = createCredentialRepository(database);
    migrationMappingRepository = createMigrationMappingRepository(database);
    settingsRepository = createSettingsRepository(database);
    monitoringRepository = createMonitoringRepository(database);
    alertingRepository = createAlertingRepository(database);
    softwareTaskRepository = createSoftwareTaskRepository(database);
    transferRepository = createTransferRepository(database);
    aiConversationRepository = createAiConversationRepository(database);
    aiUsageRepository = createAiUsageRepository(database);
    sshSessionRepository = createSshSessionRepository(database, { retentionDays: Number(process.env.SSH_SESSION_RETENTION_DAYS) || 90 });
    agentRepository = createAgentRepository(database);
    userRepository = createUserRepository(database);
    userAccessService = createUserAccessService({ users: userRepository });
    hostAccessResolver = createHostAccessResolver({ hosts: hostRepository, access: userAccessService });
    await sshSessionRepository.prune();
    setInterval(() => sshSessionRepository?.prune().catch(error => console.warn('[SSH_SESSION_HISTORY_PRUNE_FAILED]', error.message)), 24 * 60 * 60 * 1000).unref();
    aiContextService = createAIContextService({ hosts: hostRepository, monitoring: monitoringRepository, alerts: alertingRepository, softwareTasks: softwareTaskRepository, transfers: transferRepository });
    resolveHostConnection = createHostConnectionResolver(hostRepository, credentialRepository);
    agentRouter = createAgentRouter({ agents: agentRepository, hosts: hostRepository, monitoring: monitoringRepository, writeAuditEntry });
    persistenceRouter.use(createAssetRouter({ hosts: hostRepository, credentials: credentialRepository, hostAccessResolver, agents: agentRepository, agentChannels, monitoring: monitoringRepository, panelPublicUrl: process.env.PANEL_PUBLIC_URL, agentTlsSpkiSha256: AGENT_TLS_SPKI_SHA256, store: assetStore, mappings: migrationMappingRepository, settings: settingsRepository, writeAuditEntry, testConnection: testManagedConnection, draftTestConnection: testSSHConnection, issueConnectionTicket, resolveHostConnection, isHostActive: hostId => (activeTerminalHostSessions.get(String(hostId)) || 0) > 0, hasActiveSoftwareTask: hostId => softwareTaskRepository.hasActiveForHost(hostId), onDatabaseUnavailable: markDatabaseUnavailable, onMonitoringSettingsChanged: () => monitoringScheduler?.restart() }));
    persistenceRouter.use(createMonitoringRouter({ hosts: hostRepository, agents: agentRepository, monitoring: monitoringRepository, collector: new MonitoringCollector(), resolveHostConnection, writeAuditEntry }));
    persistenceRouter.use(createHostOperationsRouter({
      hosts: hostRepository,
      resolveHostConnection,
      operations: new HostOperationsService({ processCollector: new MonitoringCollector() }),
      writeAuditEntry,
    }));
    persistenceRouter.use(createAlertRouter({ alerts: alertingRepository, hosts: hostRepository, hostAccessResolver, writeAuditEntry }));
    const alertEvaluator = new AlertEvaluationService({ alerts: alertingRepository, channels: alertingRepository });
    monitoringScheduler = new MonitoringScheduler({ hosts: hostRepository, resolveHostConnection, collector: new MonitoringCollector(), monitoring: monitoringRepository, settings: settingsRepository, alertEvaluator, alerting: alertingRepository, softwareTasks: softwareTaskRepository });
    notificationWorker = new NotificationWorker({ alerts: alertingRepository, channels: alertingRepository, deliver: sendWebhook });
    softwareTaskWorker = new SoftwareTaskWorker({ tasks: softwareTaskRepository, hosts: hostRepository, resolveHostConnection, settings: settingsRepository });
    persistenceRouter.use(createSoftwareTaskRouter({ tasks: softwareTaskRepository, hosts: hostRepository, settings: settingsRepository, worker: softwareTaskWorker, writeAuditEntry, store: assetStore, hostAccessResolver }));
    transferRepository.settings = settingsRepository;
    transferCoordinator = new TransferCoordinator({ transfers: transferRepository, settings: settingsRepository, resolveHostConnection });
    await transferRepository.recoverInterrupted();
    persistenceRouter.use(createTransferRouter({ transfers: transferRepository, hosts: hostRepository, writeAuditEntry, getCoordinator: () => transferCoordinator, hostAccessResolver }));
    persistenceRouter.use(createAiContextRouter({ contextService: aiContextService, hostAccessResolver, writeAuditEntry }));
    persistenceRouter.use(createAiConversationRouter({ conversations: aiConversationRepository, writeAuditEntry }));
    persistenceRouter.use(createAiProviderRouter({ registry: aiProviderRegistry, settings: settingsRepository, store: assetStore, writeAuditEntry }));
    persistenceRouter.use(createAiUsageRouter({ usage: aiUsageRepository }));
    databaseReady = true;
  } catch (error) {
    databaseError = error;
    console.error('[DATABASE_INIT_FAILED]', JSON.stringify({ code: error.code || 'DATABASE_INIT_FAILED', operation: error.operation || 'init' }));
  }
}

async function startServer() {
  await initializePersistence();
  if (monitoringScheduler) await monitoringScheduler.start();
  if (notificationWorker) await notificationWorker.start();
  if (softwareTaskWorker) await softwareTaskWorker.start();
  server.listen(TLS_ENABLED ? HTTPS_PORT : PORT, BIND_HOST, () => {
  console.log(`
╔══════════════════════════════════════════════════════╗
║   🚀 服务器面板已启动                                ║
║   📡 前端:     ${TLS_ENABLED ? `https://localhost:${HTTPS_PORT}` : `http://localhost:${PORT}`}                  ║
║   🔌 Shell:    ${TLS_ENABLED ? 'wss' : 'ws'}://localhost:${TLS_ENABLED ? HTTPS_PORT : PORT}/ws/terminal        ║
║   📦 安装流:   ${TLS_ENABLED ? 'wss' : 'ws'}://localhost:${TLS_ENABLED ? HTTPS_PORT : PORT}/ws/software-install ║
║   📁 上传目录: ${UPLOAD_DIR}  ║
║   ⏰ 启动时间: ${new Date().toLocaleString('zh-CN')}              ║
╚══════════════════════════════════════════════════════╝
  `);
  });

  if (redirectServer) redirectServer.listen(PORT, BIND_HOST, () => console.log(`[TLS] HTTP ${PORT} 已跳转至 HTTPS ${HTTPS_PORT}`));
}

startServer().catch(error => {
  console.error('[SERVER_START_FAILED]', JSON.stringify({ code: error.code || 'SERVER_START_FAILED' }));
  process.exitCode = 1;
});

// 优雅退出
let shuttingDown = false;
async function shutdown(signal) {
  if (shuttingDown) return;
  shuttingDown = true;
  monitoringScheduler?.stop();
  notificationWorker?.stop();
  softwareTaskWorker?.stop();
  for (const taskId of transferCoordinator?.active.keys?.() || []) transferCoordinator.cancel(taskId);
  await monitoringScheduler?.waitForIdle();
  await notificationWorker?.waitForIdle();
  await softwareTaskWorker?.waitForIdle();
  console.log(`\n收到 ${signal}，正在关闭服务...`);
  const terminalSessionWrites = [];
  wss.clients.forEach(client => {
    client._cleanupTerminalSession?.('server_shutdown');
    client.close();
    if (client._sessionHistoryQueue) terminalSessionWrites.push(client._sessionHistoryQueue);
  });
  softwareInstallerWss.clients.forEach(client => client.close());
  agentWss.clients.forEach(client => client.close());
  if (terminalSessionWrites.length) {
    await Promise.race([
      Promise.allSettled(terminalSessionWrites),
      new Promise(resolve => setTimeout(resolve, 5000)),
    ]);
  }
  redirectServer?.close();
  const forceTimer = setTimeout(() => process.exit(1), 10000);
  forceTimer.unref();
  server.close(() => {
    Promise.resolve(closeDatabase(database)).catch(error => console.error('[DATABASE_CLOSE_FAILED]', JSON.stringify({ code: error.code || 'DATABASE_CLOSE_FAILED' }))).finally(() => {
      clearTimeout(forceTimer);
      console.log('服务已关闭');
      process.exit(0);
    });
  });
}
process.on('SIGINT', () => { shutdown('SIGINT').catch(error => console.error('[SHUTDOWN_FAILED]', error)); });
process.on('SIGTERM', () => { shutdown('SIGTERM').catch(error => console.error('[SHUTDOWN_FAILED]', error)); });

function sanitizeUploadDir(dir) {
  return (dir || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '').replace(/\.\./g, '');
}
