'use strict';

/** Executes server-owned fixed remote commands with separate bounded outputs. */
const { runSshCommand } = require('../software/ssh');

function trimOutput(value, maxBytes) {
  const text = String(value || '');
  const bytes = Buffer.byteLength(text);
  if (bytes <= maxBytes) return { value: text, truncated: false };
  const source = Buffer.from(text); let end = Math.max(0, maxBytes);
  while (end > 0 && (source[end] & 0xc0) === 0x80) end -= 1;
  return { value: source.subarray(0, end).toString('utf8'), truncated: true };
}

class RemoteCommandExecutor {
  constructor({ sshCommand = runSshCommand, stdoutBytes = 1024 * 1024, stderrBytes = 256 * 1024 } = {}) {
    this.sshCommand = sshCommand;
    this.stdoutBytes = stdoutBytes;
    this.stderrBytes = stderrBytes;
  }

  async run(connection, command, { timeoutMs = 15000, signal } = {}) {
    const result = await this.sshCommand(connection, command, { timeoutMs, signal, maxStdoutBytes: this.stdoutBytes, maxStderrBytes: this.stderrBytes });
    const stdout = trimOutput(result.stdout, this.stdoutBytes);
    const stderr = trimOutput(result.stderr, this.stderrBytes);
    return { code: Number.isInteger(result.code) ? result.code : 1, signal: result.signal || null, stdout: stdout.value, stderr: stderr.value, outputTruncated: stdout.truncated || stderr.truncated };
  }
}

module.exports = { RemoteCommandExecutor, trimOutput };
