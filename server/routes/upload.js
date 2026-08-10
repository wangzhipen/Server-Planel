/** 分片上传初始化、状态、分片接收及合并接口。 */
const express = require('express');
const multer = require('multer');
const fs = require('fs');
const path = require('path');
const { v4: uuidv4 } = require('uuid');
const { mkdirpSync } = require('mkdirp');
const { uploadRateLimit } = require('../middleware/rateLimit');
const { uploadFilesToRemote } = require('../remote-upload');

module.exports = function createUploadRouter({ uploadDir, safePath }) {
  const tempRoot = path.join(uploadDir, '.chunks');
  mkdirpSync(tempRoot);
  const router = express.Router();
  router.use(uploadRateLimit);
  const remoteTempRoot = path.join(uploadDir, '.remote-upload-temp');
  mkdirpSync(remoteTempRoot);
  const remoteUpload = multer({
    storage: multer.diskStorage({
      destination: (_req, _file, cb) => { mkdirpSync(remoteTempRoot); cb(null, remoteTempRoot); },
      filename: (_req, file, cb) => cb(null, `${uuidv4()}_${path.basename(file.originalname).replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_')}`),
    }),
    limits: { fileSize: 5 * 1024 * 1024 * 1024, files: 10, parts: 20 },
  });
  const chunkUpload = multer({ storage: multer.memoryStorage(), limits: { fileSize: 5 * 1024 * 1024 + 1024 } });
  const remoteUploadMiddleware = (req, res, next) => remoteUpload.array('files', 10)(req, res, error => {
    if (error) (req.files || []).forEach(file => fs.unlink(file.path, () => {}));
    next(error);
  });
  router.post('/upload/remote', remoteUploadMiddleware, async (req, res) => {
    const files = req.files || [];
    if (!files.length) return res.status(400).json({ success: false, message: '没有接收到文件' });
    try {
      const remoteFiles = await uploadFilesToRemote({
        host: req.body.host,
        port: req.body.port,
        username: req.body.username,
        password: req.body.password,
        privateKey: req.body.privateKey,
      }, files, req.body.targetDir);
      res.json({ success: true, files: remoteFiles, count: remoteFiles.length, targetDir: req.body.targetDir });
    } catch (error) {
      res.status(502).json({ success: false, message: `远程上传失败：${error.message}` });
    } finally {
      files.forEach(file => fs.unlink(file.path, () => {}));
    }
  });
  setInterval(() => {
    if (!fs.existsSync(remoteTempRoot)) return;
    const cutoff = Date.now() - 24 * 60 * 60 * 1000;
    fs.readdirSync(remoteTempRoot).forEach(name => {
      const file = path.join(remoteTempRoot, name);
      try { if (fs.statSync(file).mtimeMs < cutoff) fs.unlinkSync(file); } catch { /* ignore stale cleanup races */ }
    });
  }, 60 * 60 * 1000).unref();
  router.post('/upload/init', (req, res) => {
    const { name, totalChunks, targetDir = '' } = req.body || {};
    if (!name || !Number.isInteger(totalChunks) || totalChunks < 1) return res.status(400).json({ success: false, message: '分片参数无效' });
    const uploadId = uuidv4();
    const dir = path.join(tempRoot, uploadId);
    mkdirpSync(dir);
    fs.writeFileSync(path.join(dir, 'meta.json'), JSON.stringify({ name: path.basename(name), totalChunks, targetDir: String(targetDir) }));
    res.json({ success: true, uploadId });
  });
  router.post('/upload/chunk', chunkUpload.single('chunk'), (req, res) => {
    const uploadId = String(req.body?.uploadId || ''); const index = Number(req.body?.index);
    const dir = path.join(tempRoot, uploadId);
    if (!/^[a-f0-9-]{36}$/i.test(uploadId) || !Number.isInteger(index) || !req.file || !fs.existsSync(dir)) return res.status(400).json({ success: false, message: '分片参数无效' });
    const meta = JSON.parse(fs.readFileSync(path.join(dir, 'meta.json'), 'utf8'));
    if (index < 0 || index >= meta.totalChunks) return res.status(400).json({ success: false, message: '分片索引超出范围' });
    fs.writeFileSync(path.join(dir, `${index}.part`), req.file.buffer);
    res.json({ success: true, index });
  });
  router.get('/upload/status/:uploadId', (req, res) => {
    const id = req.params.uploadId; const dir = path.join(tempRoot, id);
    if (!/^[a-f0-9-]{36}$/i.test(id) || !fs.existsSync(dir)) return res.status(404).json({ success: false, message: '上传任务不存在' });
    res.json({ success: true, uploaded: fs.readdirSync(dir).filter(name => /^\d+\.part$/.test(name)).map(name => Number(name.split('.')[0])) });
  });
  router.post('/upload/merge', (req, res) => {
    const id = String(req.body?.uploadId || ''); const dir = path.join(tempRoot, id);
    if (!/^[a-f0-9-]{36}$/i.test(id) || !fs.existsSync(dir)) return res.status(404).json({ success: false, message: '上传任务不存在' });
    const meta = JSON.parse(fs.readFileSync(path.join(dir, 'meta.json'), 'utf8'));
    const parts = Array.from({ length: meta.totalChunks }, (_, index) => path.join(dir, `${index}.part`));
    if (parts.some(file => !fs.existsSync(file))) return res.status(400).json({ success: false, message: '分片不完整' });
    const destinationDir = safePath(meta.targetDir); mkdirpSync(destinationDir);
    const destination = path.join(destinationDir, `${Date.now()}_${meta.name.replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_')}`);
    const output = fs.createWriteStream(destination);
    let index = 0;
    const fail = error => { output.destroy(); fs.unlink(destination, () => {}); if (!res.headersSent) res.status(500).json({ success: false, message: `合并分片失败: ${error.message}` }); };
    output.on('error', fail);
    const append = () => { if (index === parts.length) return output.end(() => { fs.rmSync(dir, { recursive: true, force: true }); res.json({ success: true, path: path.relative(uploadDir, destination).replace(/\\/g, '/') }); }); fs.createReadStream(parts[index++]).on('error', fail).on('end', append).pipe(output, { end: false }); };
    append();
  });
  setInterval(() => { if (!fs.existsSync(tempRoot)) return; const cutoff = Date.now() - 24 * 60 * 60 * 1000; fs.readdirSync(tempRoot).forEach(name => { const dir = path.join(tempRoot, name); if (fs.statSync(dir).mtimeMs < cutoff) fs.rmSync(dir, { recursive: true, force: true }); }); }, 60 * 60 * 1000).unref();
  return router;
};
