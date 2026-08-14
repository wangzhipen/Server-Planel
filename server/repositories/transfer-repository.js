'use strict';

/** SQLite persistence boundary for durable, resumable file transfer tasks. */
const { randomUUID } = require('node:crypto');

const TYPES = new Set(['local_upload', 'sftp_upload', 'oss_upload']);
const STATUSES = new Set(['pending', 'running', 'interrupted', 'success', 'failed', 'cancelled']);
const TERMINAL_STATUSES = new Set(['success', 'failed', 'cancelled']);
const ACTIVE_STATUSES = new Set(['pending', 'running']);
const CHUNK_STATUSES = new Set(['pending', 'uploaded', 'verified', 'failed']);

function timestamp(value = new Date()) { return new Date(value).toISOString(); }
function text(value, max = 1024) { return String(value || '').trim().slice(0, max); }
function number(value, fallback = 0) { const parsed = Number(value); return Number.isFinite(parsed) ? parsed : fallback; }
function parseMetadata(value) { try { return JSON.parse(value || '{}'); } catch { return {}; } }
function notFound() { const error = new Error('Transfer task does not exist'); error.code = 'TRANSFER_NOT_FOUND'; return error; }
function invalidState() { const error = new Error('Transfer task state does not allow this operation'); error.code = 'TRANSFER_STATE_INVALID'; return error; }

function normalizeTask(row) {
  if (!row) return null;
  return {
    id: row.id, type: row.type, direction: row.direction, hostId: row.host_id,
    sourceType: row.source_type, sourceName: row.source_name, sourcePath: row.source_path,
    destinationType: row.destination_type, destinationPath: row.destination_path, fileName: row.file_name,
    totalBytes: row.total_bytes, transferredBytes: row.transferred_bytes, status: row.status, phase: row.phase,
    progressPercent: row.progress_percent, speedBytesPerSec: row.speed_bytes_per_sec, etaSeconds: row.eta_seconds,
    checksumAlgorithm: row.checksum_algorithm, checksumExpected: row.checksum_expected, checksumActual: row.checksum_actual,
    resumeSupported: Boolean(row.resume_supported), createdByUserId: row.created_by_user_id, createdByUsername: row.created_by_username,
    createdAt: row.created_at, startedAt: row.started_at, updatedAt: row.updated_at, finishedAt: row.finished_at,
    errorCode: row.error_code, errorMessage: row.error_message, cancelRequested: Boolean(row.cancel_requested), metadata: parseMetadata(row.metadata_json),
  };
}
function normalizeChunk(row) { return { index: row.chunk_index, offsetBytes: row.offset_bytes, sizeBytes: row.size_bytes, status: row.status, checksum: row.checksum, createdAt: row.created_at, updatedAt: row.updated_at }; }
function normalizeEvent(row) { return { type: row.event_type, message: row.message, createdAt: row.created_at }; }

function createTransferRepository(database, { now = () => new Date(), id = randomUUID } = {}) {
  async function get(idValue, source = database) { return normalizeTask(await source.get('SELECT * FROM transfer_tasks WHERE id = ?', [String(idValue)])); }
  async function appendEvent(taskId, eventType, message, source = database) {
    const createdAt = timestamp(now());
    await source.run('INSERT INTO transfer_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [String(taskId), text(eventType, 64), text(message, 2048), createdAt]);
  }
  async function create(input = {}, source = null) {
    const task = {
      id: id(), type: text(input.type, 32), direction: text(input.direction || 'upload', 16), hostId: text(input.hostId, 128) || null,
      sourceType: text(input.sourceType, 64), sourceName: text(input.sourceName, 512) || null, sourcePath: text(input.sourcePath, 2048) || null,
      destinationType: text(input.destinationType, 64), destinationPath: text(input.destinationPath, 2048) || null, fileName: text(input.fileName, 512),
      totalBytes: number(input.totalBytes, -1), resumeSupported: input.resumeSupported === true,
      checksumAlgorithm: input.checksumExpected ? 'sha256' : null, checksumExpected: text(input.checksumExpected, 128) || null,
      createdByUserId: text(input.createdByUserId, 128) || null, createdByUsername: text(input.createdByUsername, 128) || null,
      metadata: input.metadata && typeof input.metadata === 'object' && !Array.isArray(input.metadata) ? input.metadata : {},
    };
    if (!TYPES.has(task.type) || task.direction !== 'upload' || !task.sourceType || !task.destinationType || !task.fileName || !Number.isInteger(task.totalBytes) || task.totalBytes < 0) throw new Error('Transfer task is invalid');
    if (task.type === 'sftp_upload' && !task.hostId) throw new Error('SFTP transfer requires a Host ID');
    const metadataJson = JSON.stringify(task.metadata);
    if (metadataJson.length > 8192 || /password|private.?key|ticket|token|secret|credential/i.test(metadataJson)) throw new Error('Transfer metadata is invalid');
    const createdAt = timestamp(now());
    const persist = async tx => {
      await tx.run(`INSERT INTO transfer_tasks (id, type, direction, host_id, source_type, source_name, source_path, destination_type, destination_path, file_name, total_bytes, status, phase, checksum_algorithm, checksum_expected, resume_supported, created_by_user_id, created_by_username, created_at, updated_at, metadata_json)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', 'initializing', ?, ?, ?, ?, ?, ?, ?, ?)`, [task.id, task.type, task.direction, task.hostId, task.sourceType, task.sourceName, task.sourcePath, task.destinationType, task.destinationPath, task.fileName, task.totalBytes, task.checksumAlgorithm, task.checksumExpected, task.resumeSupported ? 1 : 0, task.createdByUserId, task.createdByUsername, createdAt, createdAt, metadataJson]);
      await appendEvent(task.id, 'created', 'Transfer task created', tx);
      return get(task.id, tx);
    };
    return source ? persist(source) : database.transaction(persist);
  }
  async function list({ status = '', type = '', hostId = '', hostIds = null, createdByUserId = '', limit = 50, offset = 0 } = {}) {
    if (status && !STATUSES.has(String(status))) throw new Error('Transfer status filter is invalid');
    if (type && !TYPES.has(String(type))) throw new Error('Transfer type filter is invalid');
    const safeLimit = Math.max(1, Math.min(100, Math.floor(number(limit, 50)))); const safeOffset = Math.max(0, Math.floor(number(offset, 0)));
    const filters = []; const params = [];
    if (status) { filters.push('status = ?'); params.push(status); } if (type) { filters.push('type = ?'); params.push(type); } if (hostId) { filters.push('host_id = ?'); params.push(String(hostId)); }
    else if (Array.isArray(hostIds)) {
      const allowed = [...new Set(hostIds.map(String).filter(Boolean))];
      const clauses = allowed.length ? [`host_id IN (${allowed.map(() => '?').join(', ')})`] : [];
      params.push(...allowed);
      if (createdByUserId) { clauses.push("((host_id IS NULL OR host_id = '') AND created_by_user_id = ?)"); params.push(String(createdByUserId)); }
      filters.push(clauses.length ? `(${clauses.join(' OR ')})` : '1 = 0');
    }
    const where = filters.length ? `WHERE ${filters.join(' AND ')}` : '';
    const total = await database.get(`SELECT COUNT(*) AS count FROM transfer_tasks ${where}`, params);
    const rows = await database.all(`SELECT * FROM transfer_tasks ${where} ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, [...params, safeLimit, safeOffset]);
    return { tasks: rows.map(normalizeTask), total: total.count, limit: safeLimit, offset: safeOffset };
  }
  async function events(taskId, { limit = 100 } = {}) {
    const safeLimit = Math.max(1, Math.min(200, Math.floor(number(limit, 100))));
    return (await database.all('SELECT * FROM transfer_events WHERE task_id = ? ORDER BY id DESC LIMIT ?', [String(taskId), safeLimit])).reverse().map(normalizeEvent);
  }
  async function chunks(taskId) { return (await database.all('SELECT * FROM transfer_chunks WHERE task_id = ? ORDER BY chunk_index ASC', [String(taskId)])).map(normalizeChunk); }
  async function start(taskId, phase = 'uploading') {
    return database.transaction(async tx => { const task = await get(taskId, tx); if (!task) throw notFound(); if (!['pending', 'interrupted'].includes(task.status)) throw invalidState(); const at = timestamp(now()); await tx.run("UPDATE transfer_tasks SET status = 'running', phase = ?, started_at = COALESCE(started_at, ?), updated_at = ?, error_code = NULL, error_message = NULL WHERE id = ?", [text(phase, 64), at, at, task.id]); await appendEvent(task.id, task.status === 'interrupted' ? 'resumed' : 'started', task.status === 'interrupted' ? 'Transfer resumed' : 'Transfer started', tx); return get(task.id, tx); });
  }
  async function updateProgress(taskId, input = {}) {
    const task = await get(taskId); if (!task) throw notFound(); if (!ACTIVE_STATUSES.has(task.status)) throw invalidState();
    const transferredBytes = Math.max(0, Math.min(task.totalBytes, Math.floor(number(input.transferredBytes, task.transferredBytes)))); const speed = Math.max(0, number(input.speedBytesPerSec, task.speedBytesPerSec || 0)); const eta = speed > 0 ? Math.ceil((task.totalBytes - transferredBytes) / speed) : null; const percent = task.totalBytes ? Number((transferredBytes / task.totalBytes * 100).toFixed(2)) : 100; const at = timestamp(now());
    await database.run('UPDATE transfer_tasks SET transferred_bytes = ?, progress_percent = ?, speed_bytes_per_sec = ?, eta_seconds = ?, phase = ?, updated_at = ? WHERE id = ?', [transferredBytes, percent, speed || null, eta, text(input.phase || task.phase, 64), at, task.id]);
    return get(task.id);
  }
  async function upsertChunk(taskId, input = {}) {
    const task = await get(taskId); if (!task) throw notFound(); const index = Math.floor(number(input.index, -1)); const offset = Math.floor(number(input.offsetBytes, -1)); const size = Math.floor(number(input.sizeBytes, -1)); const status = text(input.status || 'uploaded', 16); const checksum = text(input.checksum, 128) || null;
    if (!task.resumeSupported || index < 0 || offset < 0 || size < 1 || !CHUNK_STATUSES.has(status)) throw new Error('Transfer chunk is invalid');
    const current = await database.get('SELECT * FROM transfer_chunks WHERE task_id = ? AND chunk_index = ?', [task.id, index]);
    if (current && (current.size_bytes !== size || current.offset_bytes !== offset || (current.checksum && checksum && current.checksum !== checksum))) { const error = new Error('Existing transfer chunk does not match'); error.code = 'TRANSFER_CHUNK_CONFLICT'; throw error; }
    const at = timestamp(now());
    if (!current) await database.run('INSERT INTO transfer_chunks (task_id, chunk_index, offset_bytes, size_bytes, status, checksum, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)', [task.id, index, offset, size, status, checksum, at, at]);
    else await database.run('UPDATE transfer_chunks SET status = ?, checksum = COALESCE(?, checksum), updated_at = ? WHERE task_id = ? AND chunk_index = ?', [status, checksum, at, task.id, index]);
    return (await chunks(task.id)).find(item => item.index === index);
  }
  async function finish(taskId, input = {}) {
    const status = text(input.status, 16); if (!TERMINAL_STATUSES.has(status)) throw new Error('Transfer completion status is invalid');
    return database.transaction(async tx => { const task = await get(taskId, tx); if (!task) throw notFound(); if (TERMINAL_STATUSES.has(task.status)) return task; const at = timestamp(now()); const transferred = status === 'success' ? task.totalBytes : Math.min(task.totalBytes, Math.max(0, Math.floor(number(input.transferredBytes, task.transferredBytes)))); const expected = task.checksumExpected; const actual = text(input.checksumActual, 128) || null; const mismatch = status === 'success' && expected && expected !== actual; const finalStatus = mismatch ? 'failed' : status; const errorCode = mismatch ? 'TRANSFER_CHECKSUM_MISMATCH' : (text(input.errorCode, 128) || null); const errorMessage = mismatch ? 'SHA-256 checksum does not match the expected value' : (text(input.errorMessage, 2048) || null); await tx.run('UPDATE transfer_tasks SET status = ?, phase = ?, transferred_bytes = ?, progress_percent = ?, checksum_actual = ?, error_code = ?, error_message = ?, finished_at = ?, updated_at = ?, cancel_requested = CASE WHEN ? = \'cancelled\' THEN 1 ELSE cancel_requested END WHERE id = ?', [finalStatus, finalStatus === 'success' ? 'complete' : finalStatus, transferred, finalStatus === 'success' ? 100 : task.progressPercent, actual, errorCode, errorMessage, at, at, finalStatus, task.id]); await appendEvent(task.id, finalStatus === 'success' ? 'completed' : finalStatus, finalStatus === 'success' ? 'Transfer completed' : (errorMessage || `Transfer ${finalStatus}`), tx); return get(task.id, tx); });
  }
  async function requestCancel(taskId) {
    return database.transaction(async tx => { const task = await get(taskId, tx); if (!task) throw notFound(); if (TERMINAL_STATUSES.has(task.status)) throw invalidState(); const at = timestamp(now()); if (task.status === 'pending') { await tx.run("UPDATE transfer_tasks SET status = 'cancelled', phase = 'cancelled', cancel_requested = 1, finished_at = ?, updated_at = ? WHERE id = ?", [at, at, task.id]); await appendEvent(task.id, 'cancelled', 'Transfer cancelled before execution', tx); } else { await tx.run('UPDATE transfer_tasks SET cancel_requested = 1, updated_at = ? WHERE id = ?', [at, task.id]); await appendEvent(task.id, 'cancel_requested', 'Transfer cancellation requested', tx); } return { task: await get(task.id, tx), running: task.status === 'running' }; });
  }
  async function requeue(taskId) {
    return database.transaction(async tx => {
      const task = await get(taskId, tx);
      if (!task) throw notFound();
      if (task.status !== 'interrupted' || !task.resumeSupported) throw invalidState();
      const at = timestamp(now());
      await tx.run("UPDATE transfer_tasks SET status = 'pending', phase = 'queued', cancel_requested = 0, error_code = NULL, error_message = NULL, updated_at = ? WHERE id = ?", [at, task.id]);
      await appendEvent(task.id, 'queued', 'Transfer queued for resume', tx);
      return get(task.id, tx);
    });
  }
  async function markInterrupted(taskId, message = 'Transfer interrupted') { return finish(taskId, { status: 'failed', errorCode: 'TRANSFER_INTERRUPTED', errorMessage: message }); }
  async function recoverInterrupted() { const at = timestamp(now()); const result = await database.run("UPDATE transfer_tasks SET status = 'interrupted', phase = 'interrupted', error_code = 'TRANSFER_INTERRUPTED', error_message = 'Service restarted before transfer completed', updated_at = ? WHERE status = 'running'", [at]); await database.run("INSERT INTO transfer_events (task_id, event_type, message, created_at) SELECT id, 'interrupted', 'Service restarted before transfer completed', ? FROM transfer_tasks WHERE status = 'interrupted' AND updated_at = ?", [at, at]); return result.changes; }
  async function cleanup({ before } = {}) { const cutoff = timestamp(before || new Date(Date.now() - 30 * 24 * 60 * 60 * 1000)); return database.run("DELETE FROM transfer_tasks WHERE status IN ('success', 'failed', 'cancelled') AND finished_at IS NOT NULL AND finished_at < ?", [cutoff]); }
  async function hasActiveForHost(hostId, source = database) { const row = await source.get("SELECT COUNT(*) AS count FROM transfer_tasks WHERE host_id = ? AND status IN ('pending', 'running')", [String(hostId)]); return row.count > 0; }
  return { create, get, list, events, chunks, start, updateProgress, upsertChunk, finish, requestCancel, requeue, markInterrupted, recoverInterrupted, cleanup, hasActiveForHost, appendEvent };
}

module.exports = { createTransferRepository, TERMINAL_STATUSES, ACTIVE_STATUSES };
