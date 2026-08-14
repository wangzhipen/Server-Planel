'use strict';

/** SQLite persistence boundary for durable, host-isolated software deployment tasks. */
const { randomUUID } = require('node:crypto');

const TERMINAL_STATUSES = new Set(['success', 'failed', 'cancelled']);
const ACTIVE_STATUSES = new Set(['pending', 'running']);
const LOG_STREAMS = new Set(['stdout', 'stderr', 'system']);
const MAX_LOG_MESSAGE_LENGTH = 16 * 1024;
const MAX_LOG_LINES = 10000;

function timestamp(value = new Date()) { return new Date(value).toISOString(); }
function boundedText(value, max = 1024) { return String(value || '').trim().slice(0, max); }
function normalizeTask(row) {
  if (!row) return null;
  let options = {};
  try { options = JSON.parse(row.options_json || '{}'); } catch { options = {}; }
  return {
    id: row.id, hostId: row.host_id, hostName: row.host_name_snapshot, hostAddress: row.host_address_snapshot,
    operation: row.operation, software: row.software, version: row.version, status: row.status, phase: row.phase,
    progress: row.progress, createdByUserId: row.created_by_user_id, createdByUsername: row.created_by_username,
    createdAt: row.created_at, queuedAt: row.queued_at, startedAt: row.started_at, finishedAt: row.finished_at,
    exitCode: row.exit_code, errorCode: row.error_code, errorMessage: row.error_message,
    cancelRequested: Boolean(row.cancel_requested), attempt: row.attempt, options, timeoutSeconds: row.timeout_seconds,
    workerHeartbeatAt: row.worker_heartbeat_at,
  };
}

function normalizeLog(row) { return { sequence: row.sequence, stream: row.stream, message: row.message, createdAt: row.created_at }; }
function taskNotFound() { const error = new Error('Software task does not exist'); error.code = 'TASK_NOT_FOUND'; return error; }
function invalidTransition() { const error = new Error('Software task state does not allow this operation'); error.code = 'TASK_STATE_INVALID'; return error; }

function createSoftwareTaskRepository(database, { now = () => new Date(), id = randomUUID } = {}) {
  async function get(idValue, source = database) {
    return normalizeTask(await source.get('SELECT * FROM software_tasks WHERE id = ?', [String(idValue)]));
  }

  async function create(input = {}, source = null) {
    const nowValue = timestamp(now());
    const task = {
      id: id(), hostId: boundedText(input.hostId, 128), hostName: boundedText(input.hostName, 256), hostAddress: boundedText(input.hostAddress, 253),
      operation: boundedText(input.operation, 24), software: boundedText(input.software, 128), version: boundedText(input.version, 128),
      createdByUserId: boundedText(input.createdByUserId, 128) || null, createdByUsername: boundedText(input.createdByUsername, 128) || null,
      options: input.options && typeof input.options === 'object' && !Array.isArray(input.options) ? input.options : {},
      timeoutSeconds: Number(input.timeoutSeconds),
    };
    if (!task.hostId || !task.hostName || !task.hostAddress || !['install', 'uninstall'].includes(task.operation) || !task.software || !task.version || !Number.isInteger(task.timeoutSeconds) || task.timeoutSeconds < 60 || task.timeoutSeconds > 7200) throw new Error('Software task is invalid');
    const optionsJson = JSON.stringify(task.options);
    if (optionsJson.length > 4096) throw new Error('Software task options are invalid');
    const persist = async tx => {
      await tx.run(`INSERT INTO software_tasks (id, host_id, host_name_snapshot, host_address_snapshot, operation, software, version, status, phase, progress, created_by_user_id, created_by_username, created_at, queued_at, options_json, timeout_seconds)
        VALUES (?, ?, ?, ?, ?, ?, ?, 'pending', 'queued', 0, ?, ?, ?, ?, ?, ?)`, [task.id, task.hostId, task.hostName, task.hostAddress, task.operation, task.software, task.version, task.createdByUserId, task.createdByUsername, nowValue, nowValue, optionsJson, task.timeoutSeconds]);
      await tx.run('INSERT INTO software_task_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [task.id, 'created', '任务已进入部署队列', nowValue]);
      return get(task.id, tx);
    };
    return source ? persist(source) : database.transaction(persist);
  }

  async function list({ status = '', hostId = '', hostIds = null, limit = 50, offset = 0 } = {}) {
    const allowed = ['', 'pending', 'running', 'success', 'failed', 'cancelled'];
    if (!allowed.includes(String(status))) throw new Error('Software task status filter is invalid');
    const safeLimit = Math.max(1, Math.min(100, Number(limit) || 50)); const safeOffset = Math.max(0, Number(offset) || 0);
    const filters = []; const params = [];
    if (status) { filters.push('status = ?'); params.push(status); }
    if (hostId) { filters.push('host_id = ?'); params.push(String(hostId)); }
    else if (Array.isArray(hostIds)) {
      const allowed = [...new Set(hostIds.map(String).filter(Boolean))];
      filters.push(allowed.length ? `host_id IN (${allowed.map(() => '?').join(', ')})` : '1 = 0');
      params.push(...allowed);
    }
    const where = filters.length ? `WHERE ${filters.join(' AND ')}` : '';
    const total = await database.get(`SELECT COUNT(*) AS count FROM software_tasks ${where}`, params);
    const rows = await database.all(`SELECT * FROM software_tasks ${where} ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, [...params, safeLimit, safeOffset]);
    return { tasks: rows.map(normalizeTask), total: total.count, limit: safeLimit, offset: safeOffset };
  }

  async function claimNext({ excludedHostIds = [] } = {}) {
    const exclusions = [...new Set(excludedHostIds.map(value => String(value)).filter(Boolean))];
    return database.transaction(async tx => {
      const busyRows = await tx.all("SELECT DISTINCT host_id FROM software_tasks WHERE status = 'running' AND host_id IS NOT NULL");
      const blocked = new Set([...exclusions, ...busyRows.map(row => row.host_id)]);
      const placeholders = [...blocked].map(() => '?').join(', ');
      const query = `SELECT id FROM software_tasks WHERE status = 'pending'${blocked.size ? ` AND host_id NOT IN (${placeholders})` : ''} ORDER BY created_at ASC, id ASC LIMIT 1`;
      const candidate = await tx.get(query, [...blocked]);
      if (!candidate) return null;
      const startedAt = timestamp(now());
      const claimed = await tx.run("UPDATE software_tasks SET status = 'running', phase = 'claiming', started_at = ?, worker_heartbeat_at = ?, attempt = attempt + 1 WHERE id = ? AND status = 'pending'", [startedAt, startedAt, candidate.id]);
      if (claimed.changes !== 1) return null;
      await tx.run('INSERT INTO software_task_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [candidate.id, 'started', '任务已由部署工作进程领取', startedAt]);
      return get(candidate.id, tx);
    });
  }

  async function updateProgress(idValue, { phase, progress, heartbeat = true } = {}) {
    const task = await get(idValue); if (!task) throw taskNotFound(); if (task.status !== 'running') throw invalidTransition();
    const safeProgress = progress === undefined ? task.progress : Math.max(task.progress, Math.min(100, Math.max(0, Number(progress) || 0)));
    const safePhase = boundedText(phase || task.phase, 64) || task.phase;
    const heartbeatAt = heartbeat ? timestamp(now()) : task.workerHeartbeatAt;
    await database.run("UPDATE software_tasks SET phase = ?, progress = ?, worker_heartbeat_at = ? WHERE id = ? AND status = 'running'", [safePhase, safeProgress, heartbeatAt, task.id]);
    return get(task.id);
  }

  async function finish(idValue, result = {}) {
    const task = await get(idValue); if (!task) throw taskNotFound(); if (task.status !== 'running') throw invalidTransition();
    const status = result.status; if (!TERMINAL_STATUSES.has(status)) throw new Error('Software task result is invalid');
    const finishedAt = timestamp(now()); const phase = boundedText(result.phase || (status === 'success' ? 'completed' : status), 64);
    await database.transaction(async tx => {
      const update = await tx.run("UPDATE software_tasks SET status = ?, phase = ?, progress = ?, finished_at = ?, worker_heartbeat_at = ?, exit_code = ?, error_code = ?, error_message = ? WHERE id = ? AND status = 'running'", [status, phase, status === 'success' ? 100 : task.progress, finishedAt, finishedAt, Number.isInteger(result.exitCode) ? result.exitCode : null, boundedText(result.errorCode, 128) || null, boundedText(result.errorMessage, 2048) || null, task.id]);
      if (update.changes !== 1) throw invalidTransition();
      await tx.run('INSERT INTO software_task_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [task.id, status, boundedText(result.message || (status === 'success' ? '软件部署任务已完成' : '软件部署任务未完成'), 2048), finishedAt]);
    });
    return get(task.id);
  }

  async function requestCancel(idValue) {
    return database.transaction(async tx => {
      const task = await get(idValue, tx); if (!task) throw taskNotFound();
      const changedAt = timestamp(now());
      if (task.status === 'pending') {
        const update = await tx.run("UPDATE software_tasks SET status = 'cancelled', phase = 'cancelled', cancel_requested = 1, finished_at = ?, error_code = 'TASK_CANCELLED', error_message = '任务在开始前已取消' WHERE id = ? AND status = 'pending'", [changedAt, task.id]);
        if (update.changes !== 1) throw invalidTransition();
        await tx.run('INSERT INTO software_task_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [task.id, 'cancelled', '任务在开始前已取消', changedAt]);
        return { task: await get(task.id, tx), running: false };
      }
      if (task.status !== 'running') throw invalidTransition();
      const update = await tx.run("UPDATE software_tasks SET cancel_requested = 1, phase = 'cancelling', worker_heartbeat_at = ? WHERE id = ? AND status = 'running' AND cancel_requested = 0", [changedAt, task.id]);
      if (update.changes) await tx.run('INSERT INTO software_task_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [task.id, 'cancel_requested', '已请求取消，正在尝试终止远程命令', changedAt]);
      return { task: await get(task.id, tx), running: true };
    });
  }

  async function appendLog(idValue, { stream = 'system', message = '' } = {}) {
    if (!LOG_STREAMS.has(stream)) throw new Error('Software task log stream is invalid');
    const task = await get(idValue); if (!task) throw taskNotFound();
    const original = String(message || ''); const text = original.slice(0, MAX_LOG_MESSAGE_LENGTH);
    return database.transaction(async tx => {
      const count = await tx.get('SELECT COUNT(*) AS count FROM software_task_logs WHERE task_id = ?', [task.id]);
      if (count.count >= MAX_LOG_LINES - 1) {
        if (count.count === MAX_LOG_LINES - 1) {
          const next = await tx.get('SELECT COALESCE(MAX(sequence), 0) + 1 AS sequence FROM software_task_logs WHERE task_id = ?', [task.id]);
          await tx.run('INSERT INTO software_task_logs (task_id, sequence, stream, message, created_at) VALUES (?, ?, ?, ?, ?)', [task.id, next.sequence, 'system', '[LOG_TRUNCATED] 已达到单任务日志上限，后续输出不再持久化', timestamp(now())]);
        }
        return { stored: false, truncated: true };
      }
      const next = await tx.get('SELECT COALESCE(MAX(sequence), 0) + 1 AS sequence FROM software_task_logs WHERE task_id = ?', [task.id]);
      await tx.run('INSERT INTO software_task_logs (task_id, sequence, stream, message, created_at) VALUES (?, ?, ?, ?, ?)', [task.id, next.sequence, stream, text + (original.length > text.length ? '\n[LINE_TRUNCATED]' : ''), timestamp(now())]);
      return { stored: true, sequence: next.sequence, truncated: false };
    });
  }

  async function logs(idValue, { afterSequence = 0, limit = 200 } = {}) {
    const task = await get(idValue); if (!task) throw taskNotFound();
    const after = Math.max(0, Number(afterSequence) || 0); const safeLimit = Math.max(1, Math.min(500, Number(limit) || 200));
    const rows = await database.all('SELECT sequence, stream, message, created_at FROM software_task_logs WHERE task_id = ? AND sequence > ? ORDER BY sequence ASC LIMIT ?', [task.id, after, safeLimit]);
    return { logs: rows.map(normalizeLog), afterSequence: after, limit: safeLimit, nextSequence: rows.length ? rows[rows.length - 1].sequence : after };
  }

  async function events(idValue) { const task = await get(idValue); if (!task) throw taskNotFound(); return database.all('SELECT event_type AS eventType, message, created_at AS createdAt FROM software_task_events WHERE task_id = ? ORDER BY created_at ASC, id ASC', [task.id]); }
  async function hasActiveForHost(hostId, source = database) { const row = await source.get("SELECT 1 AS active FROM software_tasks WHERE host_id = ? AND status IN ('pending', 'running') LIMIT 1", [String(hostId)]); return Boolean(row); }
  async function recoverInterrupted() {
    const changedAt = timestamp(now());
    return database.transaction(async tx => {
      const rows = await tx.all("SELECT id FROM software_tasks WHERE status = 'running'");
      for (const row of rows) {
        await tx.run("UPDATE software_tasks SET status = 'failed', phase = 'interrupted', finished_at = ?, error_code = 'TASK_INTERRUPTED', error_message = '服务进程在任务执行期间重启，无法确认远程最终状态' WHERE id = ? AND status = 'running'", [changedAt, row.id]);
        await tx.run('INSERT INTO software_task_events (task_id, event_type, message, created_at) VALUES (?, ?, ?, ?)', [row.id, 'failed', '服务进程重启，任务已标记为中断', changedAt]);
      }
      return rows.length;
    });
  }
  async function removeOlderThan({ tasksBefore, logsBefore }) {
    const taskCutoff = timestamp(tasksBefore); const logCutoff = timestamp(logsBefore);
    return database.transaction(async tx => {
      const logs = await tx.run('DELETE FROM software_task_logs WHERE created_at < ?', [logCutoff]);
      const tasks = await tx.run("DELETE FROM software_tasks WHERE finished_at IS NOT NULL AND finished_at < ? AND status IN ('success', 'failed', 'cancelled')", [taskCutoff]);
      return { logs: logs.changes, tasks: tasks.changes };
    });
  }
  return { create, get, list, claimNext, updateProgress, finish, requestCancel, appendLog, logs, events, hasActiveForHost, recoverInterrupted, removeOlderThan };
}

module.exports = { createSoftwareTaskRepository, MAX_LOG_MESSAGE_LENGTH, MAX_LOG_LINES };
