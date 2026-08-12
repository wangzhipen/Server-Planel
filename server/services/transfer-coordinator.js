'use strict';

/** Coordinates resumable SFTP transfer execution with bounded global and per-host concurrency. */
const path = require('node:path');
const { createReadStream } = require('node:fs');
const { connectSftp, ensureRemoteDirectory, normalizeRemoteDirectory, safeRemoteFileName, sftpCall } = require('../remote-upload');

function setting(value, fallback, min, max) { const parsed = Number(value?.value); return Number.isInteger(parsed) && parsed >= min && parsed <= max ? parsed : fallback; }
function remoteTempPath(directory, fileName, taskId) { return path.posix.join(directory, `.${safeRemoteFileName(fileName)}.panel-transfer-${taskId}.part`); }
function transferError(error) { const mapped = new Error(error.message || 'SFTP transfer failed'); mapped.code = /no space|ENOSPC/i.test(error.message || '') ? 'TRANSFER_REMOTE_STORAGE_FULL' : 'TRANSFER_SFTP_WRITE_FAILED'; return mapped; }

class TransferCoordinator {
  constructor({ transfers, settings, resolveHostConnection, connect = connectSftp }) { this.transfers = transfers; this.settings = settings; this.resolveHostConnection = resolveHostConnection; this.connect = connect; this.active = new Map(); this.runningHosts = new Map(); this.drainTimer = null; }
  async limits() { return { global: setting(await this.settings.get('transfer.maxConcurrency'), 4, 1, 10), perHost: setting(await this.settings.get('transfer.hostMaxConcurrency'), 2, 1, 5) }; }
  async runSftp(taskId) {
    if (this.active.has(taskId)) return this.active.get(taskId)._promise;
    const task = await this.transfers.get(taskId); if (!task || task.type !== 'sftp_upload') throw new Error('SFTP transfer task does not exist');
    const limits = await this.limits(); const activeForHost = this.runningHosts.get(task.hostId) || 0;
    if (this.active.size >= limits.global || activeForHost >= limits.perHost) { this.scheduleDrain(); return null; }
    const controller = new AbortController(); this.runningHosts.set(task.hostId, activeForHost + 1);
    const execution = this.execute(task, controller).finally(() => { this.active.delete(task.id); const remaining = (this.runningHosts.get(task.hostId) || 1) - 1; if (remaining) this.runningHosts.set(task.hostId, remaining); else this.runningHosts.delete(task.hostId); this.scheduleDrain(); });
    controller._promise = execution; this.active.set(task.id, controller); return execution;
  }
  cancel(taskId) { const item = this.active.get(String(taskId)); if (!item) return false; item.abort(); return true; }
  scheduleDrain() { if (this.drainTimer) return; this.drainTimer = setTimeout(() => { this.drainTimer = null; this.drain().catch(() => {}); }, 250); this.drainTimer.unref?.(); }
  async drain() { const { tasks } = await this.transfers.list({ type: 'sftp_upload', status: 'pending', limit: 100 }); for (const task of tasks) { const result = await this.runSftp(task.id); if (result === null) break; } }
  async execute(task, controller) {
    let conn; let sftp;
    try {
      await this.transfers.start(task.id, 'connecting'); const connection = await this.resolveHostConnection(task.hostId, 'transfer'); ({ conn, sftp } = await this.connect(connection));
      const directory = normalizeRemoteDirectory(task.destinationPath); await ensureRemoteDirectory(sftp, directory);
      const tempPath = remoteTempPath(directory, task.fileName, task.id); const finalPath = path.posix.join(directory, safeRemoteFileName(task.fileName));
      let offset = 0; try { const stat = await sftpCall(sftp, 'stat', tempPath); offset = Number(stat.size) || 0; } catch { offset = 0; }
      if (offset > task.totalBytes) throw Object.assign(new Error('Remote temporary file is larger than the local source'), { code: 'TRANSFER_REMOTE_STATE_INVALID' });
      if (offset) await this.transfers.updateProgress(task.id, { transferredBytes: offset, phase: 'uploading' });
      const current = await this.transfers.get(task.id); if (current.cancelRequested || controller.signal.aborted) throw Object.assign(new Error('Transfer cancelled'), { code: 'TRANSFER_CANCELLED' });
      const localPath = String(current.metadata.localPath || ''); if (!localPath) throw new Error('Transfer source is unavailable');
      await this.writeFromOffset({ sftp, localPath, tempPath, offset, totalBytes: task.totalBytes, taskId: task.id, signal: controller.signal });
      if (controller.signal.aborted || (await this.transfers.get(task.id)).cancelRequested) throw Object.assign(new Error('Transfer cancelled'), { code: 'TRANSFER_CANCELLED' });
      await this.transfers.updateProgress(task.id, { transferredBytes: task.totalBytes, phase: 'verifying' }); const stat = await sftpCall(sftp, 'stat', tempPath);
      if (Number(stat.size) !== task.totalBytes) throw Object.assign(new Error('Remote file size verification failed'), { code: 'TRANSFER_REMOTE_SIZE_MISMATCH' });
      try { await sftpCall(sftp, 'stat', finalPath); throw Object.assign(new Error('Destination file already exists'), { code: 'TRANSFER_TARGET_EXISTS' }); } catch (error) { if (error.code === 'TRANSFER_TARGET_EXISTS') throw error; }
      await sftpCall(sftp, 'rename', tempPath, finalPath); await this.transfers.finish(task.id, { status: 'success', transferredBytes: task.totalBytes });
    } catch (error) {
      const latest = await this.transfers.get(task.id).catch(() => null); if (latest && !['success', 'failed', 'cancelled'].includes(latest.status)) {
        if (controller.signal.aborted || latest.cancelRequested || error.code === 'TRANSFER_CANCELLED') await this.transfers.finish(task.id, { status: 'cancelled', errorCode: 'TRANSFER_CANCELLED', errorMessage: 'Transfer cancelled by user' });
        else { const mapped = error.code ? error : transferError(error); await this.transfers.finish(task.id, { status: 'failed', errorCode: mapped.code || 'TRANSFER_SFTP_WRITE_FAILED', errorMessage: mapped.message }); }
      }
    } finally { conn?.end(); }
  }
  async writeFromOffset({ sftp, localPath, tempPath, offset, totalBytes, taskId, signal }) {
    const progressInterval = setting(await this.settings.get('transfer.progressPersistIntervalMs'), 500, 250, 5000);
    await new Promise((resolve, reject) => {
      const input = createReadStream(localPath, { start: offset });
      const output = sftp.createWriteStream(tempPath, { flags: offset ? 'a' : 'w', start: offset, autoClose: true });
      let transferred = offset; let lastPersistAt = 0;
      const abort = () => { input.destroy(Object.assign(new Error('Transfer cancelled'), { code: 'TRANSFER_CANCELLED' })); output.destroy(); };
      const fail = error => { input.destroy(); output.destroy(); reject(error); };
      signal?.addEventListener('abort', abort, { once: true });
      input.on('data', chunk => { transferred += chunk.length; const now = Date.now(); if (now - lastPersistAt >= progressInterval || transferred === totalBytes) { lastPersistAt = now; this.transfers.updateProgress(taskId, { transferredBytes: transferred, phase: 'uploading' }).catch(fail); } });
      input.on('error', fail); output.on('error', fail); output.on('close', resolve); input.pipe(output);
    });
  }
}

module.exports = { TransferCoordinator, remoteTempPath };
