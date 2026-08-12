'use strict';

const express = require('express');
const multer = require('multer');
const fs = require('fs');
const path = require('path');
const { randomUUID } = require('crypto');
const { mkdirpSync } = require('mkdirp');
const { uploadRateLimit } = require('../middleware/rateLimit');
const { uploadFilesToRemote } = require('../remote-upload');
const AggregateDiskStorage = require('../aggregate-disk-storage');
const { safeUploadFileName, validateUploadContentType } = require('../upload-policy');

const MAX_FILE_BYTES = 5 * 1024 * 1024 * 1024;
const MAX_REQUEST_BYTES = 10 * 1024 * 1024 * 1024;
const MAX_CHUNKS = 2048;
const cleanupSchedulers = new Map();
function validateTargetDir(value) {
  const raw = String(value || '');
  if (raw.includes('\0') || raw.replace(/\\/g, '/').split('/').includes('..')) throw new Error('上传目录路径无效');
  return raw;
}

module.exports = function createUploadRouter({ uploadDir, safePath, getVerifiedConnection }) {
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
  const remoteUploadMiddleware = (req, res, next) => remoteUpload.array('files', 10)(req, res, error => {
    if (error) (req.files || []).forEach(file => fs.unlink(file.path, () => {}));
    next(error);
  });
  const remoteTicketGuard = (req, res, next) => {
    const ticket = String(req.get('X-Connection-Ticket') || '');
    const hostId = String(req.get('X-Host-Id') || '');
    if (!ticket) return res.status(403).json({ success: false, message: '缺少主机连接票据' });
    if (!hostId) return res.status(400).json({ success: false, message: '缺少目标主机 ID' });
    try {
      req.remoteConnection = getVerifiedConnection(req.user, ticket, { hostId, purpose: 'upload' }, 'ssh');
      req.remoteHostId = hostId;
      next();
    } catch (error) {
      res.status(403).json({ success: false, message: error.message });
    }
  };

  router.post('/upload/remote', remoteTicketGuard, remoteUploadMiddleware, async (req, res) => {
    const files = req.files || [];
    if (!files.length) return res.status(400).json({ success: false, message: '没有接收到文件' });
    const totalBytes = files.reduce((sum, file) => sum + file.size, 0);
    if (totalBytes > MAX_REQUEST_BYTES) {
      files.forEach(file => fs.unlink(file.path, () => {}));
      return res.status(413).json({ success: false, message: '单次远程上传总大小不能超过 10GB' });
    }
    try {
      if (req.body.hostId && String(req.body.hostId) !== req.remoteHostId) throw new Error('Ticket host binding mismatch');
      const remoteFiles = await uploadFilesToRemote(req.remoteConnection, files, validateTargetDir(req.body.targetDir));
      res.json({ success: true, files: remoteFiles, count: remoteFiles.length, targetDir: req.body.targetDir });
    } catch (error) {
      const status = /票据|主机|用户/.test(error.message) ? 403 : 502;
      res.status(status).json({ success: false, message: `远程上传失败：${error.message}` });
    } finally {
      files.forEach(file => fs.unlink(file.path, () => {}));
    }
  });

  router.post('/upload/init', (req, res) => {
    const { name, totalChunks, totalSize, targetDir = '' } = req.body || {};
    const size = Number(totalSize);
    if (!name || !Number.isInteger(totalChunks) || totalChunks < 1 || totalChunks > MAX_CHUNKS || !Number.isInteger(size) || size < 1 || size > MAX_FILE_BYTES) return res.status(400).json({ success: false, message: '分片参数无效' });
    let normalizedTargetDir;
    try { normalizedTargetDir = validateTargetDir(targetDir); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    const uploadId = randomUUID();
    const dir = path.join(tempRoot, uploadId);
    mkdirpSync(dir);
    let safeName;
    try { safeName = safeUploadFileName(name); } catch (error) { return res.status(400).json({ success: false, message: error.message }); }
    fs.writeFileSync(path.join(dir, 'meta.json'), JSON.stringify({ owner: req.user?.username || '', name: safeName, totalChunks, totalSize: size, targetDir: normalizedTargetDir }));
    res.json({ success: true, uploadId });
  });

  router.post('/upload/chunk', chunkUpload.single('chunk'), (req, res) => {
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
    fs.writeFileSync(existingPart, req.file.buffer);
    res.json({ success: true, index });
  });

  router.get('/upload/status/:uploadId', (req, res) => {
    const id = req.params.uploadId; const dir = path.join(tempRoot, id);
    if (!/^[a-f0-9-]{36}$/i.test(id) || !fs.existsSync(dir)) return res.status(404).json({ success: false, message: '上传任务不存在' });
    let meta;
    try { meta = JSON.parse(fs.readFileSync(path.join(dir, 'meta.json'), 'utf8')); } catch { return res.status(400).json({ success: false, message: '上传任务元数据损坏' }); }
    if (meta.owner !== (req.user?.username || '')) return res.status(403).json({ success: false, message: '上传任务不属于当前用户' });
    res.json({ success: true, uploaded: fs.readdirSync(dir).filter(name => /^\d+\.part$/.test(name)).map(name => Number(name.split('.')[0])) });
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
    const output = fs.createWriteStream(destination);
    let index = 0; let total = 0;
    const fail = error => { output.destroy(); fs.unlink(destination, () => {}); if (!res.headersSent) res.status(500).json({ success: false, message: `合并分片失败：${error.message}` }); };
    output.on('error', fail);
    const append = () => {
      if (index === parts.length) {
        return output.end(() => {
          if (total !== meta.totalSize || total > MAX_FILE_BYTES) return fail(new Error('文件大小校验失败'));
          res.json({ success: true, path: path.relative(uploadDir, destination).replace(/\\/g, '/') });
          fs.promises.rm(dir, { recursive: true, force: true }).catch(error => {
            console.error('[UPLOAD_CLEANUP_FAILED]', JSON.stringify({ uploadId: id, error: error.message, code: error.code }));
          });
        });
      }
      const part = parts[index++];
      const stream = fs.createReadStream(part);
      stream.on('data', chunk => { total += chunk.length; });
      stream.on('error', fail).on('end', append).pipe(output, { end: false });
    };
    append();
  });

  const cleanupExpired = async () => {
    const cutoff = Date.now() - 24 * 60 * 60 * 1000;
    for (const root of [remoteTempRoot, tempRoot]) {
      if (!fs.existsSync(root)) continue;
      for (const name of fs.readdirSync(root)) {
        const entry = path.join(root, name);
        try {
          if (fs.statSync(entry).mtimeMs < cutoff) await fs.promises.rm(entry, { recursive: true, force: true });
        } catch (error) {
          if (error.code !== 'ENOENT') console.error('[UPLOAD_CLEANUP_FAILED]', JSON.stringify({ path: entry, error: error.message, code: error.code }));
        }
      }
    }
  };
  let scheduler = cleanupSchedulers.get(tempRoot);
  if (!scheduler) {
    const cleanupTimer = setInterval(() => { cleanupExpired().catch(error => console.error('[UPLOAD_CLEANUP_FAILED]', error.message)); }, 60 * 60 * 1000);
    cleanupTimer.unref();
    scheduler = { cleanupTimer, refs: 0 };
    cleanupSchedulers.set(tempRoot, scheduler);
  }
  scheduler.refs += 1;
  router.stopCleanup = () => {
    if (!scheduler || scheduler.stopped) return;
    scheduler.refs -= 1;
    if (scheduler.refs <= 0) { scheduler.stopped = true; clearInterval(scheduler.cleanupTimer); cleanupSchedulers.delete(tempRoot); }
  };
  return router;
};
