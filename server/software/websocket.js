'use strict';

const { WebSocketServer, WebSocket } = require('ws');
const { PLATFORM_PROBE_COMMAND, validateInstallRequest, parsePlatformProbe } = require('./installer');
const { runSshCommand } = require('./ssh');
const { resolveRemoteInstallPlan } = require('./remote-plan');

const MAX_INSTALLS_PER_USER = 2;

function attachSoftwareInstaller({ server, consumeWsTicket, writeAuditEntry }) {
  const activeInstalls = new Map();
  const wss = new WebSocketServer({ noServer: true, maxPayload: 256 * 1024 });

  wss.on('connection', (ws, request) => {
    let identity;
    try {
      const ticket = new URL(request.url, 'http://localhost').searchParams.get('ticket');
      identity = consumeWsTicket(ticket);
      const key = identity.username || request.socket.remoteAddress || 'unknown';
      if ((activeInstalls.get(key) || 0) >= MAX_INSTALLS_PER_USER) {
        ws.close(1008, 'Too many software installs');
        return;
      }
      ws._installKey = key;
    } catch {
      ws.close(1008, 'Unauthorized');
      return;
    }

    let started = false;
    let finished = false;
    const send = payload => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(payload));
    };
    const release = () => {
      if (finished) return;
      finished = true;
      if (!started) return;
      const remaining = Math.max(0, (activeInstalls.get(ws._installKey) || 1) - 1);
      if (remaining) activeInstalls.set(ws._installKey, remaining); else activeInstalls.delete(ws._installKey);
    };

    ws.on('message', async raw => {
      let message;
      try { message = JSON.parse(raw.toString()); } catch { send({ type: 'error', message: '安装请求格式无效' }); return; }
      if (message.type === 'ping') { send({ type: 'pong' }); return; }
      if (message.type !== 'init' || started) return;

      started = true;
      activeInstalls.set(ws._installKey, (activeInstalls.get(ws._installKey) || 0) + 1);
      let requestData;
      try {
        requestData = validateInstallRequest(message);
        send({ type: 'status', stage: 'connecting', message: '正在连接 SSH 服务器…' });
        const probe = await runSshCommand(message, PLATFORM_PROBE_COMMAND, { timeoutMs: 30000 });
        if (probe.code !== 0) throw new Error(probe.stderr.trim() || '服务器环境探测失败');
        const platform = parsePlatformProbe(probe.stdout);
        send({ type: 'status', stage: 'resolving', message: '正在解析目标仓库中的二进制版本…' });
        const plan = await resolveRemoteInstallPlan(message, requestData, platform);
        send({ type: 'platform', platform });
        send({ type: 'plan', plan: { ...plan, script: undefined } });
        send({ type: 'status', stage: 'installing', message: `开始安装 ${requestData.softwareId} ${requestData.version}` });
        writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', `${requestData.softwareId}@${requestData.version}`, 'started');

        const install = await runSshCommand(message, plan.script, {
          timeoutMs: 45 * 60 * 1000,
          maxCaptureBytes: 256 * 1024,
          pty: true,
          onStdout: data => send({ type: 'output', stream: 'stdout', data }),
          onStderr: data => send({ type: 'output', stream: 'stderr', data }),
        });
        if (install.code !== 0) throw new Error(`安装命令退出，状态码 ${install.code}`);
        writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', `${requestData.softwareId}@${requestData.version}`, 'success');
        send({ type: 'complete', success: true, message: '安装与版本验证完成', plan: { ...plan, script: undefined } });
      } catch (error) {
        const target = requestData ? `${requestData.softwareId}@${requestData.version}` : 'invalid-request';
        writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', target, 'failed');
        send({ type: 'error', message: error.message });
      } finally {
        release();
      }
    });

    ws.on('close', release);
    ws.on('error', release);
  });

  return wss;
}

module.exports = { attachSoftwareInstaller };
