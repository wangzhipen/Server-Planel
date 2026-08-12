'use strict';

const path = require('path');
const { Client: SSHClient } = require('ssh2');
const { normalizeSshConfig } = require('./software/ssh');
const { createHostVerifier } = require('./ssh-host-verifier');

function normalizeRemoteDirectory(value) {
  const raw = String(value || '').trim();
  if (!raw || raw.length > 4096 || !raw.startsWith('/')) throw new Error('远程目录必须是绝对路径');
  if (raw.includes('\0') || raw.split('/').includes('..')) throw new Error('远程目录路径无效');
  const normalized = path.posix.normalize(raw);
  if (normalized === '/' || normalized.startsWith('/proc') || normalized.startsWith('/sys') || normalized.startsWith('/dev')) throw new Error('不允许上传到系统特殊目录');
  return normalized;
}

function safeRemoteFileName(name) {
  const base = path.basename(String(name || 'file'));
  const safe = base.replace(/[^a-zA-Z0-9._\-\u4e00-\u9fff]/g, '_').slice(0, 180);
  return safe || 'file';
}

function connectSftp(input) {
  const config = normalizeSshConfig(input);
  const conn = new SSHClient();
  return new Promise((resolve, reject) => {
    let settled = false;
    const finish = (error, value) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (error) { conn.end(); reject(error); } else resolve({ conn, sftp: value });
    };
    const timer = setTimeout(() => finish(new Error('SSH 上传连接超时')), 30000);
    conn.on('ready', () => conn.sftp((error, sftp) => error ? finish(error) : finish(null, sftp)));
    conn.on('error', finish);
    config.hostVerifier = createHostVerifier(config.host, config.port);
    conn.connect(config);
  });
}

function sftpCall(sftp, method, ...args) {
  const timeoutMs = method === 'fastPut' ? 30 * 60 * 1000 : 30000;
  return new Promise((resolve, reject) => {
    let settled = false;
    const timer = setTimeout(() => { settled = true; reject(new Error(`SFTP ${method} 操作超时`)); }, timeoutMs);
    sftp[method](...args, (error, value) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      error ? reject(error) : resolve(value);
    });
  });
}

async function ensureRemoteDirectory(sftp, directory) {
  const segments = directory.split('/').filter(Boolean);
  let current = '';
  for (const segment of segments) {
    current += `/${segment}`;
    try { await sftpCall(sftp, 'stat', current); } catch { await sftpCall(sftp, 'mkdir', current); }
  }
}

async function uploadFilesToRemote(input, files, targetDir) {
  const directory = normalizeRemoteDirectory(targetDir);
  const { conn, sftp } = await connectSftp(input);
  try {
    await ensureRemoteDirectory(sftp, directory);
    const results = [];
    for (const file of files) {
      const savedName = `${Date.now()}_${safeRemoteFileName(file.originalname)}`;
      const remotePath = path.posix.join(directory, savedName);
      await sftpCall(sftp, 'fastPut', file.path, remotePath);
      results.push({ originalName: file.originalname, savedName, size: file.size, path: remotePath });
    }
    return results;
  } finally { conn.end(); }
}

module.exports = { normalizeRemoteDirectory, safeRemoteFileName, ensureRemoteDirectory, uploadFilesToRemote, connectSftp, sftpCall };
