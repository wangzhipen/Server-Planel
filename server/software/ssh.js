'use strict';

const { Client: SSHClient } = require('ssh2');
const { constants } = require('node:os');
const { createHostVerifier } = require('../ssh-host-verifier');

function normalizeExitStatus(code, signal) {
  if (Number.isInteger(code)) return code;
  if (signal) return 128 + (constants.signals[signal] || 1);
  return 1;
}

function normalizeSshConfig(input = {}) {
  const host = String(input.host || '').trim();
  const username = String(input.username || '').trim();
  const port = Number(input.port || 22);
  const password = typeof input.password === 'string' ? input.password : '';
  const privateKey = typeof input.privateKey === 'string' ? input.privateKey : '';

  if (!host || host.length > 253 || !/^[a-zA-Z0-9._:[\]-]+$/.test(host)) throw new Error('主机地址格式无效');
  if (!Number.isInteger(port) || port < 1 || port > 65535) throw new Error('SSH 端口无效');
  if (!username || username.length > 64 || !/^[a-zA-Z0-9._-]+$/.test(username)) throw new Error('SSH 用户名无效');
  if (!password && !privateKey) throw new Error('缺少 SSH 认证信息');
  if (password.length > 4096 || privateKey.length > 65536) throw new Error('SSH 认证信息过长');

  const config = { host, port, username, readyTimeout: 30000, hostVerifier: createHostVerifier(host, port) };
  if (password) config.password = password;
  if (privateKey) config.privateKey = privateKey;
  return config;
}

function runSshCommand(sshInput, command, options = {}) {
  const config = normalizeSshConfig(sshInput);
  const timeoutMs = Number(options.timeoutMs) || 30000;
  const maxCaptureBytes = Number(options.maxCaptureBytes) || 1024 * 1024;
  const conn = new SSHClient();

  return new Promise((resolve, reject) => {
    let settled = false;
    let stream = null;
    let stdout = '';
    let stderr = '';
    const finish = (error, result) => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      if (options.signal) options.signal.removeEventListener('abort', abort);
      if (stream && error) stream.close();
      conn.end();
      if (error) reject(error); else resolve(result);
    };
    const timer = setTimeout(() => finish(new Error('SSH 命令执行超时')), timeoutMs);
    const abort = () => finish(new Error('SSH 命令已取消'));
    if (options.signal) {
      if (options.signal.aborted) return abort();
      options.signal.addEventListener('abort', abort, { once: true });
    }

    conn.on('ready', () => {
      if (typeof options.onReady === 'function') options.onReady();
      conn.exec(command, { pty: Boolean(options.pty) }, (error, channel) => {
        if (error) return finish(error);
        stream = channel;
        channel.on('data', chunk => {
          const text = chunk.toString();
          if (stdout.length < maxCaptureBytes) stdout += text.slice(0, maxCaptureBytes - stdout.length);
          if (typeof options.onStdout === 'function') options.onStdout(text);
        });
        channel.stderr.on('data', chunk => {
          const text = chunk.toString();
          if (stderr.length < maxCaptureBytes) stderr += text.slice(0, maxCaptureBytes - stderr.length);
          if (typeof options.onStderr === 'function') options.onStderr(text);
        });
        channel.on('close', (code, signal) => finish(null, { code: normalizeExitStatus(code, signal), signal: signal || null, stdout, stderr }));
        channel.on('error', finish);
      });
    });
    conn.on('error', finish);
    conn.connect(config);
  });
}

module.exports = { normalizeSshConfig, normalizeExitStatus, runSshCommand };
