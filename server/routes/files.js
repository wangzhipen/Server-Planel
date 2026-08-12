'use strict';

const express = require('express');
const fs = require('fs');
const path = require('path');
const { mkdirpSync } = require('mkdirp');
const { isInternalUploadPath, listUploadDirectory } = require('../file-browser');

module.exports = function createFileRouter({ safePath, uploadDir }) {
  const router = express.Router();
  const root = path.resolve(uploadDir);
  const resolveFile = value => {
    const raw = String(value || '').replace(/\\/g, '/').replace(/^\/+/, '');
    if (!raw || raw === '.' || raw.includes('\0') || raw.split('/').includes('..') || isInternalUploadPath(raw)) return null;
    const file = safePath(raw);
    if (fs.existsSync(file)) {
      try {
        if (fs.lstatSync(file).isSymbolicLink()) return null;
        const relativeRealPath = path.relative(fs.realpathSync(root), fs.realpathSync(file));
        if (relativeRealPath.startsWith('..') || path.isAbsolute(relativeRealPath)) return null;
      } catch { return null; }
    }
    return path.resolve(file) === root ? null : file;
  };
  const existsFile = file => file && fs.existsSync(file) && !fs.statSync(file).isDirectory();

  router.get('/files', (req, res) => {
    const dir = String(req.query.dir || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
    if (dir.includes('\0') || dir.split('/').includes('..') || isInternalUploadPath(dir)) return res.status(400).json({ success: false, message: '目录路径无效' });
    const fullDir = safePath(dir);
    if (!fs.existsSync(fullDir)) return res.json({ files: [], dir });
    try { return res.json({ files: listUploadDirectory(fullDir, dir), dir }); }
    catch { return res.status(500).json({ success: false, files: [], dir, message: '读取目录失败' }); }
  });

  router.get('/files/download', (req, res) => {
    const file = resolveFile(req.query.path);
    if (!file) return res.status(400).json({ success: false, message: '文件路径无效' });
    if (!existsFile(file)) return res.status(404).json({ success: false, message: '文件不存在' });
    res.download(file, path.basename(file));
  });

  router.get('/files/preview', (req, res) => {
    const file = resolveFile(req.query.path);
    if (!file) return res.status(400).json({ success: false, message: '文件路径无效' });
    if (!existsFile(file)) return res.status(404).json({ success: false, message: '文件不存在' });
    const extension = path.extname(file).slice(1).toLowerCase();
    const safeText = new Set(['txt', 'md', 'json', 'js', 'css', 'html', 'xml', 'yaml', 'yml', 'log', 'sh', 'py', 'java', 'go', 'ts', 'jsx', 'tsx', 'vue', 'sql', 'ini', 'conf', 'env']);
    const safeMedia = new Set(['jpg', 'jpeg', 'png', 'gif', 'bmp', 'webp', 'ico', 'mp4', 'webm', 'ogg', 'avi', 'mkv', 'mov', 'mp3', 'wav', 'flac', 'aac']);
    if (!safeText.has(extension) && !safeMedia.has(extension)) return res.status(415).json({ success: false, message: '该文件类型不允许在线预览' });
    res.setHeader('X-Content-Type-Options', 'nosniff');
    res.setHeader('Content-Security-Policy', "sandbox; default-src 'none'; media-src blob:; img-src blob: data:");
    if (safeText.has(extension)) res.type('text/plain');
    res.sendFile(file);
  });

  router.delete('/files', (req, res) => {
    const file = resolveFile(req.body?.path);
    if (!file) return res.status(400).json({ success: false, message: '文件路径无效' });
    if (!fs.existsSync(file)) return res.status(404).json({ success: false, message: '文件不存在' });
    if (fs.lstatSync(file).isDirectory()) return res.status(409).json({ success: false, message: '目录删除需要专用操作' });
    fs.rmSync(file, { force: false });
    res.json({ success: true });
  });

  router.patch('/files/rename', (req, res) => {
    const source = resolveFile(req.body?.path);
    const name = path.basename(String(req.body?.name || '')).replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_');
    if (!source || !name || !fs.existsSync(source)) return res.status(400).json({ success: false, message: '文件或新名称无效' });
    const destination = path.join(path.dirname(source), name);
    if (fs.existsSync(destination)) return res.status(409).json({ success: false, message: '目标名称已存在' });
    fs.renameSync(source, destination);
    res.json({ success: true });
  });

  router.patch('/files/move', (req, res) => {
    const source = resolveFile(req.body?.path);
    const targetDirRaw = String(req.body?.targetDir || '').replace(/\\/g, '/').replace(/^\/+/, '');
    if (targetDirRaw.includes('\0') || targetDirRaw.split('/').includes('..') || isInternalUploadPath(targetDirRaw)) return res.status(400).json({ success: false, message: '目标目录路径无效' });
    const targetDir = targetDirRaw ? safePath(targetDirRaw) : root;
    if (!source) return res.status(400).json({ success: false, message: '文件路径无效' });
    if (!fs.existsSync(source)) return res.status(404).json({ success: false, message: '文件不存在' });
    mkdirpSync(targetDir);
    const destination = path.join(targetDir, path.basename(source));
    if (fs.existsSync(destination)) return res.status(409).json({ success: false, message: '目标已存在同名文件' });
    fs.renameSync(source, destination);
    res.json({ success: true });
  });
  return router;
};
