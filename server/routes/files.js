/** 已上传文件的浏览、下载、重命名、移动与删除接口。 */
const express = require('express');
const fs = require('fs');
const path = require('path');
const { mkdirpSync } = require('mkdirp');

module.exports = function createFileRouter({ safePath }) {
  const router = express.Router();
  const resolveFile = value => safePath(String(value || '').replace(/\\/g, '/'));
  router.get('/files/download', (req, res) => {
    const file = resolveFile(req.query.path);
    if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) return res.status(404).json({ success: false, message: '文件不存在' });
    res.download(file, path.basename(file));
  });
  router.get('/files/preview', (req, res) => {
    const file = resolveFile(req.query.path);
    if (!fs.existsSync(file) || fs.statSync(file).isDirectory()) return res.status(404).json({ success: false, message: '文件不存在' });
    res.sendFile(file);
  });
  router.delete('/files', (req, res) => {
    const file = resolveFile(req.body?.path);
    if (!fs.existsSync(file)) return res.status(404).json({ success: false, message: '文件不存在' });
    fs.rmSync(file, { recursive: true, force: false });
    res.json({ success: true });
  });
  router.patch('/files/rename', (req, res) => {
    const source = resolveFile(req.body?.path);
    const name = path.basename(String(req.body?.name || '')).replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_');
    if (!name || !fs.existsSync(source)) return res.status(400).json({ success: false, message: '文件或新名称无效' });
    const destination = path.join(path.dirname(source), name);
    if (fs.existsSync(destination)) return res.status(409).json({ success: false, message: '目标名称已存在' });
    fs.renameSync(source, destination);
    res.json({ success: true });
  });
  router.patch('/files/move', (req, res) => {
    const source = resolveFile(req.body?.path);
    const targetDir = resolveFile(req.body?.targetDir);
    if (!fs.existsSync(source)) return res.status(404).json({ success: false, message: '文件不存在' });
    mkdirpSync(targetDir);
    const destination = path.join(targetDir, path.basename(source));
    if (fs.existsSync(destination)) return res.status(409).json({ success: false, message: '目标已存在同名文件' });
    fs.renameSync(source, destination);
    res.json({ success: true });
  });
  return router;
};
