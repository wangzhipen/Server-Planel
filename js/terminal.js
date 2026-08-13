/**
 * Web Shell - xterm.js + WebSocket + 心跳
 */

const HEARTBEAT_INTERVAL = 25000;  // 25秒发一次心跳
const HEARTBEAT_TIMEOUT = 60000;   // 60秒无响应判定断开

/* 多会话实现：每个会话拥有独立 xterm、WebSocket、心跳和重连计时器。 */
function updateTerminalButtons() {
  const session = TerminalTabs.active();
  const connected = Boolean(session?.ws && session.ws.readyState === WebSocket.OPEN);
  $('#btnConnectShell').disabled = TerminalTabs.sessions.length >= APP_CONFIG.terminal.maxSessions;
  $('#btnDisconnectShell').disabled = !session;
  $('#btnClearTerminal').disabled = !session;
  $('#btnCopyTerminal').disabled = !session?.term?.hasSelection();
  $('#btnExportTerminal').disabled = !session?.term;
  $('#btnReconnectShell').disabled = !session || session.status === 'connecting' || session.status === 'reconnecting' || !AppState.isOnline;
  $('#terminalPlaceholder').style.display = session ? 'none' : 'flex';
  const status = $('#terminalStatus');
  const context = $('#terminalContext');
  if (status) { status.className = `terminal-status ${session?.status || ''}`; status.textContent = session?.status === 'connected' ? '已连接' : session?.status === 'reconnecting' ? `重连中 (${session.reconnectAttempts}/3)` : session?.status === 'error' ? '连接失败' : session ? '连接中' : '未连接'; }
  if (context) context.innerHTML = session ? `<span>主机 <b>${escapeHtml(session.cfg.host)}</b></span><span>用户 <b>${escapeHtml(session.cfg.username)}</b></span><span>会话 <b>${escapeHtml(session.cfg.name || session.cfg.host)}</b></span><span class="terminal-context-state ${connected ? 'connected' : session.status || ''}">${connected ? '已就绪' : session.status === 'error' ? '连接失败' : '等待连接'}</span>` : '选择一个会话开始使用';
  TerminalTabs.render();
}

// V1.8 reliability override: recoverable socket failures reconnect with fresh tickets.
function scheduleSessionReconnect(session) {
  if (session.manual || session.authFailed || session.reconnectTimer || !AppState.isOnline) { session.offlinePaused = !AppState.isOnline; return; }
  if (session.reconnectAttempts >= 3) { session.status = 'error'; session.failed = true; showToast('会话自动重连失败，请手动重连', 'error'); updateTerminalButtons(); return; }
  session.reconnectAttempts += 1;
  const delay = [1000, 2000, 5000][session.reconnectAttempts - 1];
  session.status = 'reconnecting';
  session.term?.writeln(`\r\n\x1b[33mReconnecting (${session.reconnectAttempts}/3)...\x1b[0m\r\n`);
  updateTerminalButtons();
  session.reconnectTimer = setTimeout(() => { session.reconnectTimer = null; if (AppState.isOnline && !session.manual) connectSession(session); }, delay);
}

async function connectSession(session) {
  const generation = (session.connectionGeneration || 0) + 1;
  session.connectionGeneration = generation;
  session.status = session.reconnectAttempts ? 'reconnecting' : 'connecting';
  session.failed = false;
  session.authFailed = false;
  updateTerminalButtons();
  if (!AppState.isOnline || session.manual || !TerminalTabs.sessions.includes(session)) return;
  try {
    if (session.cfg.hostId) {
      if (session.cfg.connectionMode !== 'agent') session.cfg.connectionTicket = await HostStore.issueTicket(session.cfg.hostId, 'terminal');
    } else if (!isConnectionTicketFresh()) throw new Error('Connection ticket expired');
    const ticket = (await http.post('/api/ws-ticket', {})).ticket;
    if (!AppState.isAuthenticated || session.manual || !TerminalTabs.sessions.includes(session) || session.connectionGeneration !== generation) return;
    const socket = new WebSocket(getWsUrl(ticket));
    session.ws = socket;
    socket.onopen = () => { if (session.connectionGeneration !== generation || session.manual || !AppState.isAuthenticated) return socket.close(); socket.send(JSON.stringify({ type: 'init', hostId: session.cfg.hostId, connectionTicket: session.cfg.connectionTicket })); };
    socket.onmessage = event => {
      if (session.connectionGeneration !== generation) return;
      let message; try { message = JSON.parse(event.data); } catch { session.term?.write(event.data); return; }
      if (message.type === 'output') session.term?.write(message.data);
      else if (message.type === 'pong') { session.lastPong = Date.now(); session.rtt = session.pingSentAt ? Date.now() - session.pingSentAt : session.rtt; }
      else if (message.type === 'connected') { session.status = 'connected'; session.connectedAt = Date.now(); session.reconnectAttempts = 0; session.term?.writeln(`\x1b[32mConnected: ${message.message || ''}\x1b[0m\r\n`); startSessionHeartbeat(session); updateTerminalButtons(); }
      else if (message.type === 'error') { session.status = 'error'; session.failed = true; session.authFailed = /ticket|unauthorized|authentication|auth(?:entication)? failed|permission|认证|凭据|主机/i.test(message.message || ''); session.term?.writeln(`\r\n\x1b[31m${message.message || 'SSH error'}\x1b[0m\r\n`); showToast(message.message || 'SSH connection failed', 'error'); socket.close(1011, 'SSH session failed'); }
      else if (message.type === 'closed') { session.status = 'reconnecting'; session.term?.writeln(`\r\n\x1b[33m${message.message || 'Shell closed'}\x1b[0m\r\n`); socket.close(1000, 'SSH shell closed'); updateTerminalButtons(); }
    };
    socket.onerror = () => { if (session.connectionGeneration === generation && !session.manual && !session.authFailed) { session.failed = false; session.term?.writeln('\r\n\x1b[33mConnection interrupted; retrying...\x1b[0m\r\n'); } };
    socket.onclose = () => { if (session.connectionGeneration !== generation) return; if (session.heartbeat) { clearInterval(session.heartbeat); session.heartbeat = null; } session.ws = null; if (!session.manual && !session.authFailed) scheduleSessionReconnect(session); else updateTerminalButtons(); };
  } catch (error) {
    session.status = 'error'; session.failed = true; session.authFailed = /ticket|unauthorized|authentication|auth(?:entication)? failed|permission|expired|认证|凭据|主机/i.test(error.message || '') || error.status === 401 || error.status === 403;
    showToast(error.message, 'error'); updateTerminalButtons();
    if (!session.authFailed && session.connectionGeneration === generation) scheduleSessionReconnect(session);
  }
}

function resumeTerminalReconnects() { TerminalTabs.sessions.forEach(session => { if (session.offlinePaused && !session.manual && !session.authFailed) { session.offlinePaused = false; scheduleSessionReconnect(session); } }); }
if (typeof window !== 'undefined') { window.addEventListener('offline', () => { TerminalTabs.sessions.forEach(session => { session.offlinePaused = true; if (session.reconnectTimer) { clearTimeout(session.reconnectTimer); session.reconnectTimer = null; } }); updateTerminalButtons(); }); window.addEventListener('online', resumeTerminalReconnects); }

function clearActiveTerminal() { const session = TerminalTabs.active(); if (session?.term) { session.term.clear(); session.term.focus(); } }
async function copyActiveTerminal() { const session = TerminalTabs.active(); if (!session?.term?.hasSelection()) return showToast('请先选择终端输出', 'info'); try { await navigator.clipboard.writeText(session.term.getSelection()); session.term.clearSelection(); showToast('终端内容已复制', 'success'); } catch { showToast('复制失败，请检查浏览器权限', 'error'); } }
function exportActiveTerminal() {
  const session = TerminalTabs.active();
  if (!session?.term) return showToast('当前没有可导出的终端会话', 'info');
  const buffer = session.term.buffer.active;
  const lines = [];
  for (let index = 0; index < buffer.length; index += 1) lines.push(buffer.getLine(index)?.translateToString(true) || '');
  const blob = new Blob([lines.join('\n')], { type: 'text/plain;charset=utf-8' });
  const link = document.createElement('a');
  const safeHost = String(session.cfg.name || session.cfg.host || 'terminal').replace(/[^a-zA-Z0-9._-]/g, '_');
  link.href = URL.createObjectURL(blob);
  link.download = `${safeHost}-${new Date().toISOString().replace(/[:.]/g, '-')}.log`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 0);
}
function reconnectActiveTerminal() { const session = TerminalTabs.active(); if (!session || !AppState.isOnline) return; session.manual = true; session.connectionGeneration += 1; session.failed = false; session.authFailed = false; session.status = 'reconnecting'; if (session.reconnectTimer) { clearTimeout(session.reconnectTimer); session.reconnectTimer = null; } if (session.heartbeat) { clearInterval(session.heartbeat); session.heartbeat = null; } if (session.ws) { session.ws.onopen = null; session.ws.onmessage = null; session.ws.onerror = null; session.ws.onclose = null; session.ws.close(); session.ws = null; } session.reconnectAttempts = 0; session.manual = false; session.term?.writeln('\r\n\x1b[33m↻ 正在重新连接...\x1b[0m\r\n'); updateTerminalButtons(); connectSession(session); }
function toggleTerminalFullscreen() { const card = document.querySelector('.terminal-card'); if (!card) return; if (document.fullscreenElement) document.exitFullscreen?.(); else card.requestFullscreen?.(); }

function openSessionTerminal(session) {
  const pane = document.createElement('div');
  pane.className = 'terminal-session-pane'; pane.dataset.terminalPane = session.id;
  $('#terminalContainer').appendChild(pane);
  TerminalTabs.render();
  session.term = new Terminal({ cursorBlink: true, fontSize: Number($('#settingTerminalFont')?.value) || 14, fontFamily: "'Fira Code', 'Cascadia Code', 'JetBrains Mono', monospace", theme: { background: '#1a1b26', foreground: '#a9b1d6', cursor: '#c0caf5', selectionBackground: '#33467c' }, scrollback: 5000 });
  session.fitAddon = new FitAddon.FitAddon(); session.term.loadAddon(session.fitAddon); session.term.open(pane); requestAnimationFrame(() => session.fitAddon.fit());
  session.term.onData(data => { if (session.ws?.readyState === WebSocket.OPEN) session.ws.send(JSON.stringify({ type: 'input', data })); });
  session.term.onResize(({ cols, rows }) => { if (session.resizeTimer) clearTimeout(session.resizeTimer); session.resizeTimer = setTimeout(() => { session.resizeTimer = null; if (session.ws?.readyState === WebSocket.OPEN) session.ws.send(JSON.stringify({ type: 'resize', cols, rows })); }, 100); });
  session.term.onSelectionChange(updateTerminalButtons);
  return pane;
}

function startSessionHeartbeat(session) { if (session.heartbeat) clearInterval(session.heartbeat); session.lastPong = Date.now(); session.heartbeat = setInterval(() => { if (!session.ws || session.ws.readyState !== WebSocket.OPEN) return; if (Date.now() - session.lastPong > HEARTBEAT_TIMEOUT) { session.term.writeln('\r\n\x1b[31m⚠ 连接超时\x1b[0m\r\n'); session.ws.close(); return; } session.ws.send(JSON.stringify({ type: 'ping' })); }, HEARTBEAT_INTERVAL); }
async function connectShell(cfg = AppState.sshConfig) {
  if (!cfg.host || !cfg.username) return showToast('请先在「连接」页面配置并测试服务器', 'error');
  if (String(cfg.platform || 'linux').toLowerCase() === 'windows') return showToast('Windows WebShell 需要单独启用并验证 OpenSSH 管理通道；当前连接验证的是 RDP。', 'error');
  if (!cfg.hostId && !isConnectionTicketFresh()) {
    if (!AppState.activeHostId) return showToast('SSH 连接票据已失效，请重新测试主机连接', 'error');
    try { cfg = await ensureSavedHostConnection(AppState.activeHostId); } catch (error) { return showToast(error.message, 'error'); }
  }
  const baseCfg = cfg === AppState.sshConfig ? { ...cfg, name: $('#sshHostName')?.value.trim() || '' } : { ...cfg };
  if (!baseCfg.hostId && !AppState.activeHostId) return showToast('请先将已验证的连接保存为 Host，再打开 WebShell', 'error');
  const sessionCfg = { ...baseCfg, hostId: baseCfg.hostId || AppState.activeHostId, connectionTicket: baseCfg.hostId ? '' : AppState.connectionTicket };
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
  $('#btnExportTerminal').addEventListener('click', exportActiveTerminal);
  $('#btnReconnectShell').addEventListener('click', reconnectActiveTerminal);
  $('#btnFullscreenTerminal').addEventListener('click', toggleTerminalFullscreen);
  document.addEventListener('selectionchange', updateTerminalButtons);
}
