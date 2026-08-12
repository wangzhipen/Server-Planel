'use strict';

/** Server-side queue worker for durable software installation and removal tasks. */
const { preflightSoftware } = require('../software/preflight');
const { runSshCommand } = require('../software/ssh');
const { sanitizeForLog } = require('../middleware/logger');

const DEFAULTS = { maxConcurrency: 2, timeoutSeconds: 1800, pollMs: 1000 };

function inRange(value, fallback, min, max) { const number = Number(value); return Number.isInteger(number) && number >= min && number <= max ? number : fallback; }
function publicError(error, fallback = '软件部署失败') { return String(error?.message || fallback).replace(/[\r\n]+/g, ' ').slice(0, 2048); }
function redactOutput(value) {
  const text = String(value || '');
  return text
    .replace(/(Authorization\s*:\s*Bearer\s+)[^\s'"`]+/gi, '$1[REDACTED]')
    .replace(/(Bearer\s+)[^\s'"`]+/gi, '$1[REDACTED]')
    .replace(/((?:password|passwd|token|secret|api[_-]?key|ticket)\s*(?:=|:|\s)\s*)([^\s'"`]+)/gi, '$1[REDACTED]')
    .slice(0, 16 * 1024);
}

class SoftwareTaskWorker {
  constructor({ tasks, hosts, resolveHostConnection, settings, preflight = preflightSoftware, runCommand = runSshCommand, setInterval: createInterval = setInterval, clearInterval: clear = clearInterval, setTimeout: createTimeout = setTimeout, clearTimeout: clearTimeoutFn = clearTimeout, pollMs = DEFAULTS.pollMs } = {}) {
    this.tasks = tasks; this.hosts = hosts; this.resolveHostConnection = resolveHostConnection; this.settings = settings; this.preflight = preflight; this.runCommand = runCommand;
    this.createInterval = createInterval; this.clearInterval = clear; this.createTimeout = createTimeout; this.clearTimeout = clearTimeoutFn; this.pollMs = pollMs;
    this.timer = null; this.active = new Map(); this.activeRun = null; this.stopping = false;
  }
  isRunning() { return this.timer !== null; }
  async readSettings() {
    const read = async (key, fallback, min, max) => inRange((await this.settings.get(key))?.value, fallback, min, max);
    return { maxConcurrency: await read('software.taskMaxConcurrency', DEFAULTS.maxConcurrency, 1, 10), timeoutSeconds: await read('software.taskTimeoutSeconds', DEFAULTS.timeoutSeconds, 60, 7200) };
  }
  async start() {
    if (this.isRunning()) return false;
    await this.tasks.recoverInterrupted();
    this.stopping = false;
    this.timer = this.createInterval(() => { this.runOnce().catch(error => console.error('[SOFTWARE_TASK_WORKER_FAILED]', JSON.stringify({ code: error?.code || 'SOFTWARE_TASK_WORKER_FAILED' }))); }, this.pollMs);
    if (typeof this.timer?.unref === 'function') this.timer.unref();
    await this.runOnce();
    return true;
  }
  stop() { if (!this.isRunning()) return false; this.stopping = true; this.clearInterval(this.timer); this.timer = null; return true; }
  async waitForIdle({ abortAfterMs = 15000 } = {}) {
    if (!this.active.size) return;
    const timeout = this.createTimeout(() => {
      for (const controller of this.active.values()) {
        controller.shutdownRequested = true;
        controller.abort();
      }
    }, abortAfterMs);
    try { await Promise.allSettled([...this.active.keys()].map(id => this.active.get(id)._promise)); }
    finally { this.clearTimeout(timeout); }
  }
  cancel(taskId) { const controller = this.active.get(String(taskId)); if (controller) controller.abort(); return Boolean(controller); }
  async runOnce() {
    if (this.activeRun || this.stopping) return false;
    const run = this.fillSlots(); this.activeRun = run;
    try { await run; return true; } finally { if (this.activeRun === run) this.activeRun = null; }
  }
  async fillSlots() {
    const config = await this.readSettings();
    while (!this.stopping && this.active.size < config.maxConcurrency) {
      const claimed = await this.tasks.claimNext({ excludedHostIds: [...this.active.values()].map(controller => controller.hostId) });
      if (!claimed) break;
      const controller = new AbortController(); controller.hostId = claimed.hostId; controller.shutdownRequested = false; controller.logQueue = Promise.resolve();
      const promise = this.execute(claimed, controller, config.timeoutSeconds).finally(() => { this.active.delete(claimed.id); });
      controller._promise = promise; this.active.set(claimed.id, controller);
    }
  }
  async log(task, stream, message) {
    const safe = sanitizeForLog(redactOutput(message));
    await this.tasks.appendLog(task.id, { stream, message: typeof safe === 'string' ? safe : JSON.stringify(safe) });
  }
  queueLog(controller, task, stream, message) {
    controller.logQueue = (controller.logQueue || Promise.resolve()).then(() => this.log(task, stream, message)).catch(error => {
      console.error('[SOFTWARE_TASK_LOG_PERSIST_FAILED]', JSON.stringify({ code: error?.code || 'SOFTWARE_TASK_LOG_PERSIST_FAILED', taskId: task.id }));
    });
    return controller.logQueue;
  }
  async flushLogs(controller) { await (controller.logQueue || Promise.resolve()); }
  async execute(task, controller, fallbackTimeoutSeconds) {
    let timeout = null; let timedOut = false; let phase = 'connecting';
    try {
      const timeoutSeconds = inRange(task.timeoutSeconds, fallbackTimeoutSeconds, 60, 7200);
      timeout = this.createTimeout(() => { timedOut = true; controller.abort(); }, timeoutSeconds * 1000);
      await this.tasks.updateProgress(task.id, { phase, progress: 5 });
      await this.queueLog(controller, task, 'system', `开始${task.operation === 'uninstall' ? '卸载' : '安装'} ${task.software} ${task.version}`);
      const host = await this.hosts.get(task.hostId);
      if (!host || !host.enabled || host.os !== 'linux') { const error = new Error('目标 Linux Host 不存在、已禁用或不受支持'); error.code = 'HOST_UNAVAILABLE'; throw error; }
      const connection = await this.resolveHostConnection(task.hostId, 'software-task');
      const request = { ...connection, softwareId: task.software, version: task.version, targetDir: task.options.targetDir, operation: task.operation };
      const preflight = await this.preflight(request, {
        signal: controller.signal,
        onStage: async (stage, message) => { phase = stage; await this.tasks.updateProgress(task.id, { phase, progress: stage === 'resolving' ? 35 : 15 }); await this.queueLog(controller, task, 'system', message); },
        onPlatform: async platform => this.queueLog(controller, task, 'system', `目标平台：${platform.id || 'unknown'} ${platform.version || ''} ${platform.architecture || ''}`),
      });
      await this.tasks.updateProgress(task.id, { phase: 'executing', progress: 45 });
      await this.queueLog(controller, task, 'system', `已生成${task.operation === 'uninstall' ? '卸载' : '安装'}计划，正在执行`);
      const result = await this.runCommand(connection, preflight.plan.script, {
        timeoutMs: timeoutSeconds * 1000, maxCaptureBytes: 256 * 1024, pty: true, signal: controller.signal,
        onStdout: data => this.queueLog(controller, task, 'stdout', data), onStderr: data => this.queueLog(controller, task, 'stderr', data),
      });
      if (result.code !== 0) { const error = new Error(`远程${task.operation === 'uninstall' ? '卸载' : '安装'}命令退出，状态码 ${result.code}`); error.code = 'REMOTE_COMMAND_FAILED'; error.exitCode = result.code; throw error; }
      await this.flushLogs(controller);
      const latest = await this.tasks.get(task.id);
      if (latest.cancelRequested) {
        await this.tasks.finish(task.id, { status: 'cancelled', phase: 'cancelled', errorCode: 'TASK_CANCELLED', errorMessage: '已在远程命令完成后确认取消请求', message: '任务已取消；远程变更可能已部分生效' });
      } else {
        await this.tasks.finish(task.id, { status: 'success', phase: 'completed', exitCode: result.code, message: '软件部署与验证完成' });
      }
    } catch (error) {
      await this.flushLogs(controller);
      const latest = await this.tasks.get(task.id).catch(() => null);
      const cancelled = Boolean(latest?.cancelRequested);
      const result = timedOut
        ? { status: 'failed', phase: 'timeout', errorCode: 'SOFTWARE_TASK_TIMEOUT', errorMessage: '软件部署超过任务超时时间', message: '任务执行超时，已尝试终止 SSH 命令' }
        : controller.shutdownRequested
          ? { status: 'failed', phase: 'interrupted', errorCode: 'TASK_INTERRUPTED', errorMessage: '服务进程关闭时中断了正在执行的任务，无法确认远程最终状态', message: '服务关闭导致任务中断，远程变更可能已部分生效' }
          : cancelled || controller.signal.aborted
          ? { status: 'cancelled', phase: 'cancelled', errorCode: 'TASK_CANCELLED', errorMessage: '已请求取消，SSH 命令已尝试终止', message: '任务已取消；远程变更可能已部分生效' }
          : { status: 'failed', phase, errorCode: String(error.code || 'SOFTWARE_TASK_FAILED').slice(0, 128), errorMessage: publicError(error), exitCode: Number.isInteger(error.exitCode) ? error.exitCode : null, message: publicError(error) };
      await this.queueLog(controller, task, 'system', result.errorMessage);
      await this.flushLogs(controller);
      await this.tasks.finish(task.id, result).catch(() => {});
    } finally { if (timeout) this.clearTimeout(timeout); }
  }
}

module.exports = { SoftwareTaskWorker, redactOutput };
