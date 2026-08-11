/**
 * Web Shell - xterm.js + WebSocket + 心跳
 */

let term = null;
let fitAddon = null;
let shellWs = null;
let heartbeatTimer = null;
let lastPong = 0;
let manualDisconnect = false;

const HEARTBEAT_INTERVAL = 25000;  // 25秒发一次心跳
const HEARTBEAT_TIMEOUT = 60000;   // 60秒无响应判定断开

function initTerminal() {
  if (term) return;

  term = new Terminal({
    cursorBlink: true,
    fontSize: 14,
    fontFamily: "'Fira Code', 'Cascadia Code', 'JetBrains Mono', monospace",
    theme: {
      background: '#1a1b26',
      foreground: '#a9b1d6',
      cursor: '#c0caf5',
      selectionBackground: '#33467c',
      black: '#15161e',
      red: '#f7768e',
      green: '#9ece6a',
      yellow: '#e0af68',
      blue: '#7aa2f7',
      magenta: '#bb9af7',
      cyan: '#7dcfff',
      white: '#a9b1d6',
    },
    scrollback: 5000,
  });

  fitAddon = new FitAddon.FitAddon();
  term.loadAddon(fitAddon);
  term.open($('#terminalEl'));
  fitAddon.fit();

  // 用户输入 → 发送到服务器
  term.onData((data) => {
    if (shellWs && shellWs.readyState === WebSocket.OPEN) {
      shellWs.send(JSON.stringify({ type: 'input', data }));
    }
  });

  // 终端大小变化
  term.onResize(({ cols, rows }) => {
    if (shellWs && shellWs.readyState === WebSocket.OPEN) {
      shellWs.send(JSON.stringify({ type: 'resize', cols, rows }));
    }
  });

  window.addEventListener('resize', debounce(() => { if (fitAddon) fitAddon.fit(); }, 200));
}

function startHeartbeat() {
  stopHeartbeat();
  lastPong = Date.now();

  heartbeatTimer = setInterval(() => {
    if (!shellWs || shellWs.readyState !== WebSocket.OPEN) {
      stopHeartbeat();
      return;
    }

    // 检查是否超时
    if (Date.now() - lastPong > HEARTBEAT_TIMEOUT) {
      term.writeln('\r\n\x1b[31m⚠ 连接超时，正在断开...\x1b[0m\r\n');
      shellWs.close();
      stopHeartbeat();
      legacyResetShellButtons();
      return;
    }

    // 发送 ping
    shellWs.send(JSON.stringify({ type: 'ping' }));
  }, HEARTBEAT_INTERVAL);
}

function stopHeartbeat() {
  if (heartbeatTimer) {
    clearInterval(heartbeatTimer);
    heartbeatTimer = null;
  }
}

function legacyConnectShell(reconnecting = false) {
  const cfg = AppState.sshConfig;
  if (!cfg.host || !cfg.username) {
    showToast('请先在「连接」页面配置并测试服务器', 'error');
    return;
  }

  // 显示终端
  $('#terminalPlaceholder').style.display = 'none';
  $('#terminalEl').style.display = 'block';
  initTerminal();
  if (!reconnecting) { AppState.wsReconnectAttempts = 0; manualDisconnect = false; term.clear(); }
  term.writeln('\x1b[33m⏳ 正在' + (reconnecting ? `重连 (${AppState.wsReconnectAttempts}/5)` : '连接') + ' ' + cfg.username + '@' + cfg.host + ':' + cfg.port + '...\x1b[0m\r\n');

  const wsUrl = getWsUrl();
  shellWs = new WebSocket(wsUrl);

  shellWs.onopen = () => {
    shellWs.send(JSON.stringify({
      type: 'init',
      host: cfg.host,
      port: cfg.port,
      username: cfg.username,
      password: cfg.password,
    }));
  };

  shellWs.onmessage = (event) => {
    try {
      const msg = JSON.parse(event.data);
      switch (msg.type) {
        case 'output':
          term.write(msg.data);
          break;
        case 'connected':
          term.writeln('\x1b[32m✓ ' + msg.message + '\x1b[0m\r\n');
          $('#btnConnectShell').disabled = true;
          $('#btnDisconnectShell').disabled = false;
          startHeartbeat();
          AppState.wsReconnectAttempts = 0;
          AppState.wsReconnecting = false;
          break;
        case 'pong':
          lastPong = Date.now();
          break;
        case 'error':
          term.writeln('\r\n\x1b[31m✗ ' + msg.message + '\x1b[0m\r\n');
          showToast(msg.message, 'error');
          break;
        case 'closed':
          term.writeln('\r\n\x1b[33m⚠ ' + (msg.message || '连接已关闭') + '\x1b[0m\r\n');
          stopHeartbeat();
          legacyResetShellButtons();
          break;
      }
    } catch (e) {
      // 非 JSON 数据直接输出
      term.write(event.data);
    }
  };

  shellWs.onerror = () => {
    term.writeln('\r\n\x1b[31m✗ WebSocket 连接失败\x1b[0m\r\n');
    showToast('WebSocket 连接失败', 'error');
    stopHeartbeat();
    legacyResetShellButtons();
  };

  shellWs.onclose = () => {
    term.writeln('\r\n\x1b[33m连接已关闭\x1b[0m\r\n');
    stopHeartbeat();
    legacyResetShellButtons();
    scheduleReconnect();
  };
}

function scheduleReconnect() {
  if (manualDisconnect || AppState.wsReconnecting || AppState.wsReconnectAttempts >= 5) {
    if (!manualDisconnect && AppState.wsReconnectAttempts >= 5) showToast('自动重连失败，请手动连接', 'error');
    return;
  }
  AppState.wsReconnecting = true;
  AppState.wsReconnectAttempts += 1;
  const delay = Math.min(1000 * 2 ** (AppState.wsReconnectAttempts - 1), 30000);
  setTimeout(() => { AppState.wsReconnecting = false; if (!manualDisconnect) connectShell(true); }, delay);
}

function legacyDisconnectShell() {
  manualDisconnect = true;
  stopHeartbeat();
  if (shellWs) {
    shellWs.close();
    shellWs = null;
  }
  if (term) term.writeln('\r\n\x1b[33m已手动断开\x1b[0m\r\n');
    legacyResetShellButtons();
}

function legacyResetShellButtons() {
  $('#btnConnectShell').disabled = false;
  $('#btnDisconnectShell').disabled = true;
}

/* 多会话实现：每个会话拥有独立 xterm、WebSocket、心跳和重连计时器。 */
function updateTerminalButtons() {
  const session = TerminalTabs.active();
  const connected = Boolean(session?.ws && session.ws.readyState === WebSocket.OPEN);
  $('#btnConnectShell').disabled = TerminalTabs.sessions.length >= APP_CONFIG.terminal.maxSessions;
  $('#btnDisconnectShell').disabled = !session;
  $('#btnClearTerminal').disabled = !session;
  $('#btnCopyTerminal').disabled = !session?.term?.hasSelection();
  $('#btnReconnectShell').disabled = !session || session.status === 'connecting' || session.status === 'reconnecting';
  $('#terminalPlaceholder').style.display = session ? 'none' : 'flex';
  const status = $('#terminalStatus');
  const context = $('#terminalContext');
  if (status) { status.className = `terminal-status ${session?.status || ''}`; status.textContent = session?.status === 'connected' ? '已连接' : session?.status === 'reconnecting' ? `重连中 (${session.reconnectAttempts}/5)` : session?.status === 'error' ? '连接失败' : session ? '连接中' : '未连接'; }
  if (context) context.innerHTML = session ? `<span>主机 <b>${escapeHtml(session.cfg.host)}</b></span><span>用户 <b>${escapeHtml(session.cfg.username)}</b></span><span>会话 <b>${escapeHtml(session.cfg.name || session.cfg.host)}</b></span><span class="terminal-context-state ${connected ? 'connected' : session.status || ''}">${connected ? '已就绪' : session.status === 'error' ? '连接失败' : '等待连接'}</span>` : '选择一个会话开始使用';
  TerminalTabs.render();
}

function clearActiveTerminal() { const session = TerminalTabs.active(); if (session?.term) { session.term.clear(); session.term.focus(); } }
async function copyActiveTerminal() { const session = TerminalTabs.active(); if (!session?.term?.hasSelection()) return showToast('请先选择终端输出', 'info'); try { await navigator.clipboard.writeText(session.term.getSelection()); session.term.clearSelection(); showToast('终端内容已复制', 'success'); } catch { showToast('复制失败，请检查浏览器权限', 'error'); } }
function reconnectActiveTerminal() { const session = TerminalTabs.active(); if (!session) return; session.manual = true; session.failed = false; session.status = 'reconnecting'; if (session.reconnectTimer) clearTimeout(session.reconnectTimer); if (session.heartbeat) clearInterval(session.heartbeat); if (session.ws) { session.ws.onclose = null; session.ws.close(); session.ws = null; } session.reconnectAttempts = 0; session.manual = false; session.term?.writeln('\r\n\x1b[33m↻ 正在重新连接...\x1b[0m\r\n'); updateTerminalButtons(); connectSession(session); }
function toggleTerminalFullscreen() { const card = document.querySelector('.terminal-card'); if (!card) return; if (document.fullscreenElement) document.exitFullscreen?.(); else card.requestFullscreen?.(); }

function openSessionTerminal(session) {
  const pane = document.createElement('div');
  pane.className = 'terminal-session-pane'; pane.dataset.terminalPane = session.id;
  $('#terminalContainer').appendChild(pane);
  TerminalTabs.render();
  session.term = new Terminal({ cursorBlink: true, fontSize: Number($('#settingTerminalFont')?.value) || 14, fontFamily: "'Fira Code', 'Cascadia Code', 'JetBrains Mono', monospace", theme: { background: '#1a1b26', foreground: '#a9b1d6', cursor: '#c0caf5', selectionBackground: '#33467c' }, scrollback: 5000 });
  session.fitAddon = new FitAddon.FitAddon(); session.term.loadAddon(session.fitAddon); session.term.open(pane); requestAnimationFrame(() => session.fitAddon.fit());
  session.term.onData(data => { if (session.ws?.readyState === WebSocket.OPEN) session.ws.send(JSON.stringify({ type: 'input', data })); });
  session.term.onResize(({ cols, rows }) => { if (session.ws?.readyState === WebSocket.OPEN) session.ws.send(JSON.stringify({ type: 'resize', cols, rows })); });
  session.term.onSelectionChange(updateTerminalButtons);
  return pane;
}

function startSessionHeartbeat(session) { if (session.heartbeat) clearInterval(session.heartbeat); session.lastPong = Date.now(); session.heartbeat = setInterval(() => { if (!session.ws || session.ws.readyState !== WebSocket.OPEN) return; if (Date.now() - session.lastPong > HEARTBEAT_TIMEOUT) { session.term.writeln('\r\n\x1b[31m⚠ 连接超时\x1b[0m\r\n'); session.ws.close(); return; } session.ws.send(JSON.stringify({ type: 'ping' })); }, HEARTBEAT_INTERVAL); }
function scheduleSessionReconnect(session) { if (session.manual || session.reconnectTimer || session.reconnectAttempts >= 5) { if (!session.manual && session.reconnectAttempts >= 5) showToast('会话自动重连失败，请手动新建连接', 'error'); return; } session.reconnectAttempts += 1; const delay = Math.min(1000 * 2 ** (session.reconnectAttempts - 1), 30000); session.term.writeln(`\r\n\x1b[33m⏳ 正在重连 (${session.reconnectAttempts}/5)...\x1b[0m\r\n`); session.reconnectTimer = setTimeout(() => { session.reconnectTimer = null; connectSession(session); }, delay); }
async function connectSession(session) {
  let ticket;
  try { ticket = (await http.post('/api/ws-ticket', {})).ticket; } catch (error) { session.failed = true; session.manual = true; showToast(error.message, 'error'); TerminalTabs.close(session.id); return; }
  session.ws = new WebSocket(getWsUrl(ticket));
  session.ws.onopen = () => session.ws.send(JSON.stringify({ type: 'init', ...session.cfg }));
  session.ws.onmessage = event => { try { const message = JSON.parse(event.data); if (message.type === 'output') session.term.write(message.data); if (message.type === 'pong') session.lastPong = Date.now(); if (message.type === 'connected') { session.reconnectAttempts = 0; session.term.writeln(`\x1b[32m✓ ${message.message}\x1b[0m\r\n`); startSessionHeartbeat(session); updateTerminalButtons(); } if (message.type === 'error') { session.term.writeln(`\r\n\x1b[31m✗ ${message.message}\x1b[0m\r\n`); showToast(message.message, 'error'); } if (message.type === 'closed') session.term.writeln(`\r\n\x1b[33m⚠ ${message.message || '连接已关闭'}\x1b[0m\r\n`); } catch { session.term.write(event.data); } };
  session.ws.onerror = () => {
    session.failed = true;
    session.manual = true;
    session.term.writeln('\r\n\x1b[31m✗ WebSocket 连接失败，已释放会话\x1b[0m\r\n');
    showToast('SSH 连接失败，会话已释放', 'error');
    setTimeout(() => { if (TerminalTabs.sessions.includes(session)) TerminalTabs.close(session.id); }, 250);
  };
  session.ws.onclose = () => { if (session.heartbeat) { clearInterval(session.heartbeat); session.heartbeat = null; } updateTerminalButtons(); if (!session.failed) scheduleSessionReconnect(session); };
}

function connectShell(cfg = AppState.sshConfig) {
  if (!cfg.host || !cfg.username) return showToast('请先在「连接」页面配置并测试服务器', 'error');
  const sessionCfg = cfg === AppState.sshConfig ? { ...cfg, name: $('#sshHostName')?.value.trim() || '' } : cfg;
  try { const session = TerminalTabs.create(sessionCfg); openSessionTerminal(session); session.term.writeln(`\x1b[33m⏳ 正在连接 ${sessionCfg.username}@${sessionCfg.host}:${sessionCfg.port}...\x1b[0m\r\n`); connectSession(session); updateTerminalButtons(); } catch (error) { showToast(error.message, 'error'); }
}

function disconnectShell() { const session = TerminalTabs.active(); if (session) { session.term?.writeln('\r\n\x1b[33m已手动断开\x1b[0m\r\n'); TerminalTabs.close(session.id); } }

function initTerminalQuickCommands() {
  const container = $('#terminalQuickCommands');
  container.innerHTML = APP_CONFIG.terminal.quickCommands.map(command => `<button class="terminal-command" data-command="${escapeHtml(command)}">${escapeHtml(command)}</button>`).join('');
  container.querySelectorAll('.terminal-command').forEach(button => button.addEventListener('click', () => {
    const session = TerminalTabs.active();
    if (!session?.ws || session.ws.readyState !== WebSocket.OPEN) return showToast('请先连接一个终端会话', 'info');
    session.ws.send(JSON.stringify({ type: 'input', data: `${button.dataset.command}\r` }));
    session.term.focus();
  }));
}

function initTerminalActions() {
  $('#btnClearTerminal').addEventListener('click', clearActiveTerminal);
  $('#btnCopyTerminal').addEventListener('click', copyActiveTerminal);
  $('#btnReconnectShell').addEventListener('click', reconnectActiveTerminal);
  $('#btnFullscreenTerminal').addEventListener('click', toggleTerminalFullscreen);
  document.addEventListener('selectionchange', updateTerminalButtons);
}

// The multi-session lifecycle is centralized here so all terminal actions share the same status model.
async function connectSession(session) {
  session.status = session.reconnectAttempts ? 'reconnecting' : 'connecting'; session.failed = false; updateTerminalButtons();
  let ticket;
  try { ticket = (await http.post('/api/ws-ticket', {})).ticket; } catch (error) { session.status = 'error'; session.failed = true; session.manual = true; showToast(error.message, 'error'); TerminalTabs.close(session.id); return; }
  session.ws = new WebSocket(getWsUrl(ticket));
  session.ws.onopen = () => session.ws.send(JSON.stringify({ type: 'init', ...session.cfg }));
  session.ws.onmessage = event => { try { const message = JSON.parse(event.data); if (message.type === 'output') session.term.write(message.data); if (message.type === 'pong') session.lastPong = Date.now(); if (message.type === 'connected') { session.status = 'connected'; session.reconnectAttempts = 0; session.term.writeln(`\x1b[32m✅ ${message.message}\x1b[0m\r\n`); startSessionHeartbeat(session); updateTerminalButtons(); } if (message.type === 'error') { session.status = 'error'; session.term.writeln(`\r\n\x1b[31m❌ ${message.message}\x1b[0m\r\n`); showToast(message.message, 'error'); updateTerminalButtons(); } if (message.type === 'closed') { session.status = 'error'; session.term.writeln(`\r\n\x1b[33m⚠ ${message.message || '连接已关闭'}\x1b[0m\r\n`); updateTerminalButtons(); } } catch { session.term.write(event.data); } };
  session.ws.onerror = () => { session.status = 'error'; session.failed = true; session.manual = true; session.term.writeln('\r\n\x1b[31m❌ WebSocket 连接失败，会话已释放\x1b[0m\r\n'); showToast('SSH 连接失败，会话已释放', 'error'); updateTerminalButtons(); setTimeout(() => { if (TerminalTabs.sessions.includes(session)) TerminalTabs.close(session.id); }, 250); };
  session.ws.onclose = () => { if (session.heartbeat) { clearInterval(session.heartbeat); session.heartbeat = null; } if (!session.failed) { session.status = 'reconnecting'; updateTerminalButtons(); scheduleSessionReconnect(session); } };
}
