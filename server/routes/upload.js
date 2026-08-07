/** 分片上传初始化、状态、分片接收及合并接口。 */
const express = require('express');
const multer = require('multer');
const fs = require('fs');
const path = require('path');
const { v4: uuidv4 } = require('uuid');
const { mkdirpSync } = require('mkdirp');
const { uploadRateLimit } = require('../middleware/rateLimit');

module.exports = function createUploadRouter({ uploadDir, safePath }) {
  const tempRoot = path.join(uploadDir, '.chunks');
  mkdirpSync(tempRoot);
  const router = express.Router();
  router.use(uploadRateLimit);
  const chunkUpload = multer({ storage: multer.memoryStorage(), limits: { fileSize: 5 * 1024 * 1024 + 1024 } });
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
