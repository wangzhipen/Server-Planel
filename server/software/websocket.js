'use strict';

const { WebSocketServer, WebSocket } = require('ws');
const { runSshCommand } = require('./ssh');
const { preflightSoftware, stageError } = require('./preflight');
const { installSoftwareBundle } = require('./bundle-install');

const MAX_INSTALLS_PER_USER = 2;

function attachSoftwareInstaller({ consumeWsTicket, writeAuditEntry, getVerifiedConnection }) {
  const activeInstalls = new Map();
  const wsServer = new WebSocketServer({ noServer: true, maxPayload: 256 * 1024 });

  wsServer.on('connection', (ws, request) => {
    let identity;
    let reserved = false;
    try {
      const ticket = new URL(request.url, 'http://localhost').searchParams.get('ticket');
      identity = consumeWsTicket(ticket);
      const key = identity.username || request.socket.remoteAddress || 'unknown';
      const active = activeInstalls.get(key) || 0;
      if (active >= MAX_INSTALLS_PER_USER) {
        ws.close(1008, 'Too many software installs');
        return;
      }
      ws._installKey = key;
      activeInstalls.set(key, active + 1);
      reserved = true;
    } catch {
      ws.close(1008, 'Unauthorized');
      return;
    }

    let started = false;
    let finished = false;
    const abortController = new AbortController();
    const send = payload => {
      if (ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(payload));
    };
    const release = () => {
      if (finished) return;
      finished = true;
      if (!reserved) return;
      reserved = false;
      const remaining = Math.max(0, (activeInstalls.get(ws._installKey) || 1) - 1);
      if (remaining) activeInstalls.set(ws._installKey, remaining); else activeInstalls.delete(ws._installKey);
    };

    ws.on('message', async raw => {
      let message;
      try { message = JSON.parse(raw.toString()); } catch { send({ type: 'error', message: '安装请求格式无效' }); return; }
      if (message.type === 'ping') { send({ type: 'pong' }); return; }
      if (message.type !== 'init' || started) return;

      started = true;
      let requestData;
      let currentStage = 'validation';
      try {
        if (!message.hostId || !message.connectionTicket || typeof getVerifiedConnection !== 'function') throw new Error('Host connection ticket is required');
        const connection = getVerifiedConnection(identity, message.connectionTicket, { hostId: message.hostId, purpose: 'software' }, 'ssh');
        const requestMessage = { ...message, ...connection };
        if (message.bundleId) {
          currentStage = 'bundle-install';
          writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', `bundle:${message.bundleId}@${message.version || 'default'}`, 'started');
          const result = await installSoftwareBundle(requestMessage, {
            signal: abortController.signal,
            onStage: (stage, statusMessage) => { currentStage = stage; send({ type: 'status', stage, message: statusMessage }); },
            onPlatform: platform => send({ type: 'platform', platform }),
            onPlan: payload => send({ type: 'bundle-plan', ...payload }),
            onStep: payload => send({ ...payload, type: 'bundle-step', event: payload.type }),
            onOutput: (stream, data) => send({ type: 'output', stream, data }),
          });
          writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', `bundle:${message.bundleId}@${message.version || 'default'}`, 'success');
          send({ type: 'complete', success: true, message: `${result.bundlePlan.name} 部署与组件验证完成`, completed: result.completed });
          return;
        }
        const preflight = await preflightSoftware(requestMessage, {
          signal: abortController.signal,
          onStage: (stage, statusMessage) => { currentStage = stage; send({ type: 'status', stage, message: statusMessage }); },
          onPlatform: platform => send({ type: 'platform', platform }),
        });
        requestData = preflight.request;
        const { plan } = preflight;
        send({ type: 'plan', plan: { ...plan, script: undefined } });
        const operation = message.operation === 'uninstall' ? 'uninstall' : 'install';
        currentStage = operation === 'uninstall' ? 'uninstalling' : 'installing';
        send({ type: 'status', stage: currentStage, message: operation === 'uninstall' ? `开始卸载 ${requestData.softwareId} ${requestData.version}` : `开始安装 ${requestData.softwareId} ${requestData.version}` });
        writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', `${operation}:${requestData.softwareId}@${requestData.version}`, 'started');

        const install = await runSshCommand(requestMessage, plan.script, {
          timeoutMs: 45 * 60 * 1000,
          maxCaptureBytes: 256 * 1024,
          pty: true,
          signal: abortController.signal,
          onStdout: data => send({ type: 'output', stream: 'stdout', data }),
          onStderr: data => send({ type: 'output', stream: 'stderr', data }),
        });
        if (install.code !== 0) throw stageError(new Error(`${operation === 'uninstall' ? '卸载' : '安装'}命令退出，状态码 ${install.code}`), currentStage, install.code);
        writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', `${operation}:${requestData.softwareId}@${requestData.version}`, 'success');
        send({ type: 'complete', success: true, message: operation === 'uninstall' ? '软件卸载与服务清理完成' : '安装与版本验证完成', plan: { ...plan, script: undefined } });
      } catch (error) {
        const target = message.bundleId ? `bundle:${message.bundleId}@${message.version || 'default'}` : requestData ? `${message.operation === 'uninstall' ? 'uninstall:' : ''}${requestData.softwareId}@${requestData.version}` : 'invalid-request';
        writeAuditEntry(request.socket.remoteAddress, 'WS /software-install', target, 'failed');
        send({ type: 'error', message: error.message, stage: error.stage || currentStage, exitCode: error.exitCode ?? null });
      } finally {
        release();
      }
    });

    ws.on('close', () => { abortController.abort(); release(); });
    ws.on('error', () => { abortController.abort(); release(); });
  });

  return wsServer;
}

module.exports = { attachSoftwareInstaller };
