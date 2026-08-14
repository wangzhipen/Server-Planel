'use strict';

const express = require('express');
const multer = require('multer');
const fs = require('fs');
const path = require('path');
const { randomUUID, createHash } = require('crypto');
const { mkdirpSync } = require('mkdirp');
const { uploadRateLimit } = require('../middleware/rateLimit');
const { uploadFilesToRemote } = require('../remote-upload');
const AggregateDiskStorage = require('../aggregate-disk-storage');
const { safeUploadFileName, validateUploadContentType } = require('../upload-policy');

const MAX_FILE_BYTES = 5 * 1024 * 1024 * 1024;
const MAX_REQUEST_BYTES = 10 * 1024 * 1024 * 1024;
const MAX_CHUNKS = 2048;
function validateTargetDir(value) {
  const raw = String(value || '');
  if (raw.includes('\0') || raw.replace(/\\/g, '/').split('/').includes('..')) throw new Error('上传目录路径无效');
  return raw;
}

module.exports = function createUploadRouter({ uploadDir, safePath, getVerifiedConnection, getHost = async () => null, getAgent = async () => null, agentChannels = null, agentFileTransfer = null, getTransfers = () => null, getTransferCoordinator = () => null }) {
  const tempRoot = path.join(uploadDir, '.chunks');
  const remoteTempRoot = path.join(uploadDir, '.remote-upload-temp');
  mkdirpSync(tempRoot); mkdirpSync(remoteTempRoot);
  const router = express.Router();
  router.use(uploadRateLimit);

  const remoteUpload = multer({
    storage: new AggregateDiskStorage({
      maxBytes: MAX_REQUEST_BYTES,
      destination: (_req, _file, cb) => { mkdirpSync(remoteTempRoot); cb(null, remoteTempRoot); },
      filename: (_req, file, cb) => {
        try { validateUploadContentType(file.mimetype); cb(null, `${randomUUID()}_${safeUploadFileName(file.originalname)}`); }
        catch (error) { cb(error); }
      },
    }),
    limits: { fileSize: MAX_FILE_BYTES, files: 10, parts: 20 },
  });
  const chunkUpload = multer({ storage: multer.memoryStorage(), limits: { fileSize: 5 * 1024 * 1024 + 1024 } });
  const remoteUploadMiddleware = (req, res, next) => remoteUpload.array('files', 10)(req, res, next);
  const remoteTicketGuard = async (req, res, next) => {
    const ticket = String(req.get('X-Connection-Ticket') || '');
    const hostId = String(req.get('X-Host-Id') || '');
    if (!hostId) return res.status(400).json({ success: false, message: '缺少目标主机 ID' });
    try {
      const host = await getHost(hostId);
      if (host?.connectionMode === 'agent') {
        const agent = await getAgent(hostId);
        if (!agent || !agentChannels?.online(agent.agentId) || !agentFileTransfer) return res.status(503).json({ success: false, message: 'Agent 运维通道离线' });
        req.remoteAgent = agent; req.remoteHostId = hostId; return next();
      }
      if (!ticket) return res.status(403).json({ success: false, message: '缺少主机连接票据' });
      req.remoteConnection = getVerifiedConnection(req.user, ticket, { hostId, purpose: 'upload' }, 'ssh');
      req.remoteHostId = hostId;
      next();
    } catch (error) {
      res.status(403).json({ success: false, message: error.message });
    }
  };

  router.post('/upload/remote', remoteTicketGuard, remoteUploadMiddleware, async (req, res) => {
    const files = req.files || [];
    let delegated = false;
    if (!files.length) return res.status(400).json({ success: false, message: '没有接收到文件' });
    const totalBytes = files.reduce((sum, file) => sum + file.size, 0);
    if (totalBytes > MAX_REQUEST_BYTES) return res.status(413).json({ success: false, message: '单次远程上传总大小不能超过 10GB' });
    try {
      if (req.body.hostId && String(req.body.hostId) !== req.remoteHostId) throw new Error('Ticket host binding mismatch');
      const transfers = getTransfers(); const coordinator = getTransferCoordinator(); const targetDir = validateTargetDir(req.body.targetDir);
      if (req.remoteAgent) {
        const remoteFiles = await agentFileTransfer.upload({ agentId: req.remoteAgent.agentId, hostId: req.remoteHostId, userId: req.user?.id || req.user?.username }, files, targetDir);
        return res.json({ success: true, files: remoteFiles, count: remoteFiles.length, targetDir, transport: 'agent' });
      }
      if (!transfers || !coordinator) { const remoteFiles = await uploadFilesToRemote(req.remoteConnection, files, targetDir); return res.json({ success: true, files: remoteFiles, count: remoteFiles.length, targetDir }); }
      const tasks = [];
      for (const file of files) {
        const task = await transfers.create({ type: 'sftp_upload', direction: 'upload', hostId: req.remoteHostId, sourceType: 'panel_temp', sourceName: file.originalname, destinationType: 'sftp', destinationPath: targetDir, fileName: file.originalname, totalBytes: file.size, resumeSupported: true, createdByUserId: req.user?.id || null, createdByUsername: req.user?.username, metadata: { localPath: file.path } });
        tasks.push(task); Promise.resolve(coordinator.runSftp(task.id)).catch(() => {});
      }
      delegated = true;
      res.status(202).json({ success: true, tasks: tasks.map(task => ({ ...task, metadata: { ...task.metadata, localPath: undefined } })), count: tasks.length, targetDir });
    } catch (error) {
      const status = /票据|主机|用户/.test(error.message) ? 403 : 502;
      res.status(status).json({ success: false, message: `远程上传失败：${error.message}` });
    } finally { if (!delegated) console.warn('[REMOTE_UPLOAD_RETAINED]', JSON.stringify({ count: files.length, reason: 'automatic deletion disabled' })); }
  });

  router.post('/upload/init', async (req, res) => {
    const { name, totalChunks, totalSize, targetDir = '', transferTaskId = '', checksumExpected = '' } = req.body || {};
    const size = Number(totalSize);
    if (!name || !Number.isInteger(totalChunks) || totalChunks < 1 || totalChunks > MAX_CHUNKS || !Number.isInteger(size) || size < 1 || size > MAX_FILE_BYTES) return res.status(400).json({ success: false, message: '分片参数无效' });
    let normalizedTargetDir;
    try { normalizedTargetDir = validateTargetDir(targetDir); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    let safeName;
    try { safeName = safeUploadFileName(name); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    const transfers = getTransfers(); let task = null;
    try {
      if (transferTaskId && transfers) { task = await transfers.get(String(transferTaskId)); if (!task || task.type !== 'local_upload' || task.totalBytes !== size || task.fileName !== name || task.destinationPath !== normalizedTargetDir) throw Object.assign(new Error('Transfer task does not match upload session'), { code: 'TRANSFER_TASK_MISMATCH' }); }
      else if (transfers) task = await transfers.create({ type: 'local_upload', direction: 'upload', sourceType: 'browser', sourceName: name, destinationType: 'panel_storage', destinationPath: normalizedTargetDir, fileName: name, totalBytes: size, resumeSupported: true, checksumExpected, createdByUserId: req.user?.id || null, createdByUsername: req.user?.username, metadata: { totalChunks } });
      if (task) await transfers.start(task.id, 'uploading');
    } catch (error) { return res.status(error.code === 'TRANSFER_TASK_MISMATCH' ? 409 : 400).json({ success: false, message: error.message, code: error.code || 'TRANSFER_TASK_CREATE_FAILED' }); }
    const uploadId = randomUUID();
    const dir = path.join(tempRoot, uploadId);
    mkdirpSync(dir);
    fs.writeFileSync(path.join(dir, 'meta.json'), JSON.stringify({ owner: req.user?.username || '', name: safeName, totalChunks, totalSize: size, targetDir: normalizedTargetDir, transferTaskId: task?.id || '', checksumExpected: String(checksumExpected || '').trim() }));
    res.json({ success: true, uploadId, transferTaskId: task?.id || '' });
  });

  router.post('/upload/chunk', chunkUpload.single('chunk'), async (req, res) => {
    const uploadId = String(req.body?.uploadId || ''); const index = Number(req.body?.index);
    const dir = path.join(tempRoot, uploadId);
    if (!/^[a-f0-9-]{36}$/i.test(uploadId) || !Number.isInteger(index) || !req.file || !fs.existsSync(dir)) return res.status(400).json({ success: false, message: '分片参数无效' });
    let meta;
    try { meta = JSON.parse(fs.readFileSync(path.join(dir, 'meta.json'), 'utf8')); } catch { return res.status(400).json({ success: false, message: '上传任务元数据损坏' }); }
    if (meta.owner !== (req.user?.username || '')) return res.status(403).json({ success: false, message: '上传任务不属于当前用户' });
    if (index < 0 || index >= meta.totalChunks) return res.status(400).json({ success: false, message: '分片索引超出范围' });
    const expectedSize = index === meta.totalChunks - 1 ? meta.totalSize - (meta.totalChunks - 1) * 5 * 1024 * 1024 : 5 * 1024 * 1024;
    if (expectedSize <= 0 || req.file.size !== expectedSize) return res.status(400).json({ success: false, message: '分片大小不匹配上传任务' });
    const existingPart = path.join(dir, `${index}.part`);
    const currentTotal = fs.readdirSync(dir).filter(name => /^\d+\.part$/.test(name)).reduce((sum, name) => sum + (name === `${index}.part` ? 0 : fs.statSync(path.join(dir, name)).size), 0);
    if (currentTotal + req.file.size > meta.totalSize) return res.status(413).json({ success: false, message: '分片大小超过文件声明限制' });
    const checksum = createHash('sha256').update(req.file.buffer).digest('hex'); const duplicate = fs.existsSync(existingPart);
    if (duplicate && createHash('sha256').update(fs.readFileSync(existingPart)).digest('hex') !== checksum) return res.status(409).json({ success: false, message: 'Existing chunk content differs from retry', code: 'TRANSFER_CHUNK_CONFLICT' });
    if (!duplicate) fs.writeFileSync(existingPart, req.file.buffer);
    try { const transfers = getTransfers(); if (meta.transferTaskId && transfers) { await transfers.upsertChunk(meta.transferTaskId, { index, offsetBytes: index * 5 * 1024 * 1024, sizeBytes: req.file.size, status: 'uploaded', checksum }); const uploadedBytes = fs.readdirSync(dir).filter(name => /^\d+\.part$/.test(name)).reduce((sum, name) => sum + fs.statSync(path.join(dir, name)).size, 0); await transfers.updateProgress(meta.transferTaskId, { transferredBytes: uploadedBytes, phase: 'uploading' }); } res.json({ success: true, index, duplicate }); }
    catch (error) { res.status(409).json({ success: false, message: error.message, code: error.code || 'TRANSFER_CHUNK_FAILED' }); }
  });

  router.get('/upload/status/:uploadId', (req, res) => {
    const id = req.params.uploadId; const dir = path.join(tempRoot, id);
    if (!/^[a-f0-9-]{36}$/i.test(id) || !fs.existsSync(dir)) return res.status(404).json({ success: false, message: '上传任务不存在' });
    let meta;
    try { meta = JSON.parse(fs.readFileSync(path.join(dir, 'meta.json'), 'utf8')); } catch { return res.status(400).json({ success: false, message: '上传任务元数据损坏' }); }
    if (meta.owner !== (req.user?.username || '')) return res.status(403).json({ success: false, message: '上传任务不属于当前用户' });
    res.json({ success: true, uploaded: fs.readdirSync(dir).filter(name => /^\d+\.part$/.test(name)).map(name => Number(name.split('.')[0])), transferTaskId: meta.transferTaskId || '' });
  });

  router.post('/upload/merge', (req, res) => {
    const id = String(req.body?.uploadId || ''); const dir = path.join(tempRoot, id);
    if (!/^[a-f0-9-]{36}$/i.test(id) || !fs.existsSync(dir)) return res.status(404).json({ success: false, message: '上传任务不存在' });
    let meta;
    try { meta = JSON.parse(fs.readFileSync(path.join(dir, 'meta.json'), 'utf8')); } catch { return res.status(400).json({ success: false, message: '上传任务元数据损坏' }); }
    if (meta.owner !== (req.user?.username || '')) return res.status(403).json({ success: false, message: '上传任务不属于当前用户' });
    const parts = Array.from({ length: meta.totalChunks }, (_, index) => path.join(dir, `${index}.part`));
    if (parts.some(file => !fs.existsSync(file))) return res.status(400).json({ success: false, message: '分片不完整' });
    const destinationDir = safePath(meta.targetDir); mkdirpSync(destinationDir);
    const destination = path.join(destinationDir, `${Date.now()}_${meta.name.replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_')}`);
    const staging = `${destination}.tmp-${id}`;
    const output = fs.createWriteStream(staging); const checksum = createHash('sha256');
    let index = 0; let total = 0;
    const fail = error => { output.destroy(); if (!res.headersSent) res.status(500).json({ success: false, message: `合并分片失败：${error.message}` }); };
    output.on('error', fail);
    const append = () => {
      if (index === parts.length) {
        return output.end(() => {
          if (total !== meta.totalSize || total > MAX_FILE_BYTES) return fail(new Error('文件大小校验失败'));
          const actual = checksum.digest('hex');
          if (meta.checksumExpected && meta.checksumExpected !== actual) {
            if (meta.transferTaskId && getTransfers()) getTransfers().finish(meta.transferTaskId, { status: 'failed', transferredBytes: total, checksumActual: actual, errorCode: 'TRANSFER_CHECKSUM_MISMATCH', errorMessage: 'SHA-256 checksum does not match the expected value' }).catch(() => {});
            return fail(new Error('SHA-256 checksum does not match the expected value'));
          }
          fs.promises.rename(staging, destination).then(async () => {
            if (meta.transferTaskId && getTransfers()) await getTransfers().finish(meta.transferTaskId, { status: 'success', transferredBytes: total, checksumActual: actual });
            res.json({ success: true, path: path.relative(uploadDir, destination).replace(/\\/g, '/'), transferTaskId: meta.transferTaskId || '', checksumAlgorithm: 'sha256', checksumActual: actual });
          }).catch(error => fail(error));
          console.info('[CHUNK_UPLOAD_RETAINED]', JSON.stringify({ uploadId: id, reason: 'automatic deletion disabled' }));
        });
      }
      const part = parts[index++];
      const stream = fs.createReadStream(part);
      stream.on('data', chunk => { total += chunk.length; checksum.update(chunk); });
      stream.on('error', fail).on('end', append).pipe(output, { end: false });
    };
    append();
  });

  return router;
};
