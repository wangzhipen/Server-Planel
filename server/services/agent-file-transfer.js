'use strict';

/** Streams validated upload files through an authenticated Agent WSS channel. */
const crypto = require('crypto');
const fs = require('fs');
const path = require('path');
const { normalizeRemoteDirectory, safeRemoteFileName } = require('../remote-upload');

function createAgentFileTransfer({ channels, sessions = null, timeoutMs = 30000, chunkSize = 64 * 1024, maxConcurrentPerAgent = 2 } = {}) {
  const pending = new Map();
  const activeByAgent = new Map();

  function waitFor(binding, transferId, expectedTypes, message) {
    const agentId = String(binding.agentId || '');
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => { pending.delete(transferId); reject(new Error('Agent 文件传输响应超时')); }, timeoutMs);
      timer.unref?.();
      pending.set(transferId, { agentId, hostId: String(binding.hostId || ''), userId: String(binding.userId || ''), purpose: 'upload', expectedTypes: new Set(expectedTypes), resolve: value => { clearTimeout(timer); resolve(value); }, reject: error => { clearTimeout(timer); reject(error); } });
      if (!channels.send(agentId, message)) { clearTimeout(timer); pending.delete(transferId); reject(new Error('Agent 运维通道离线')); }
    });
  }

  function route(agentId, message) {
    const transferId = String(message.transferId || '');
    const waiter = pending.get(transferId);
    if (!waiter || waiter.agentId !== agentId) return false;
    try { sessions?.assert({ sessionId: transferId, agentId, hostId: waiter.hostId, userId: waiter.userId, purpose: waiter.purpose }); } catch { return false; }
    if (message.type === 'file.error') { pending.delete(transferId); waiter.reject(new Error(String(message.message || 'Agent 文件写入失败'))); return true; }
    if (!waiter.expectedTypes.has(message.type)) return false;
    pending.delete(transferId); waiter.resolve(message); return true;
  }

  function detach(agentId) {
    for (const [transferId, waiter] of pending) {
      if (waiter.agentId !== agentId) continue;
      pending.delete(transferId); waiter.reject(new Error('Agent 运维通道已断开'));
    }
  }

  async function upload(context, files, targetDir) {
    const binding = typeof context === 'object' ? context : { agentId: context };
    const id = String(binding.agentId || '');
    if (!channels.online(id)) throw new Error('Agent 运维通道离线');
    const active = activeByAgent.get(id) || 0;
    if (active >= maxConcurrentPerAgent) throw new Error('Agent 文件传输任务过多，请稍后重试');
    const directory = normalizeRemoteDirectory(targetDir);
    activeByAgent.set(id, active + 1);
    try {
      const results = [];
      for (const file of files) {
        const transferId = crypto.randomUUID();
        const checksum = crypto.createHash('sha256');
        if (sessions) sessions.create({ sessionId: transferId, agentId: id, hostId: binding.hostId, userId: binding.userId, purpose: 'upload' });
        const savedName = `${Date.now()}_${safeRemoteFileName(file.originalname)}`;
        let transferred = 0; let sequence = 0;
        await waitFor(binding, transferId, ['file.opened'], { type: 'file.open', transferId, directory, name: savedName, size: file.size });
        try {
          for await (const chunk of fs.createReadStream(file.path, { highWaterMark: chunkSize })) {
            transferred += chunk.length;
            checksum.update(chunk);
            await waitFor(binding, transferId, ['file.ack'], { type: 'file.data', transferId, sequence, data: chunk.toString('base64') });
            sequence += 1;
          }
          const checksumActual = checksum.digest('hex');
          const completed = await waitFor(binding, transferId, ['file.completed'], { type: 'file.close', transferId, size: transferred, checksum: checksumActual });
          if (completed.checksum !== checksumActual) throw new Error('Agent 文件 SHA-256 校验失败');
          results.push({ originalName: file.originalname, savedName, size: transferred, path: completed.path || path.posix.join(directory, savedName), checksumAlgorithm: 'sha256', checksumActual });
        } catch (error) {
          channels.send(id, { type: 'file.abort', transferId });
          throw error;
        } finally {
          sessions?.close(transferId);
        }
      }
      return results;
    } finally {
      const remaining = Math.max(0, (activeByAgent.get(id) || 1) - 1);
      if (remaining) activeByAgent.set(id, remaining); else activeByAgent.delete(id);
    }
  }

  return { upload, route, detach };
}

module.exports = { createAgentFileTransfer };
