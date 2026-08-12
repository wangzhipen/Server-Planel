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
function reconnectActiveTerminal() { const session = TerminalTabs.active(); if (!session) return; session.manual = true; session.failed = false; session.status = 'reconnecting'; if (session.reconnectTimer) clearTimeout(session.reconnectTimer); if (session.heartbeat) clearInterval(session.heartbeat); if (session.ws) { session.ws.onopen = null; session.ws.onmessage = null; session.ws.onerror = null; session.ws.onclose = null; session.ws.close(); session.ws = null; } session.reconnectAttempts = 0; session.manual = false; session.term?.writeln('\r\n\x1b[33m↻ 正在重新连接...\x1b[0m\r\n'); updateTerminalButtons(); connectSession(session); }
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
async function connectShell(cfg = AppState.sshConfig) {
  if (!cfg.host || !cfg.username) return showToast('请先在「连接」页面配置并测试服务器', 'error');
  if (String(cfg.platform || 'linux').toLowerCase() === 'windows') return showToast('Windows WebShell 需要单独启用并验证 OpenSSH 管理通道；当前连接验证的是 RDP。', 'error');
  if (!cfg.hostId && !isConnectionTicketFresh()) {
    if (!AppState.activeHostId) return showToast('SSH 连接票据已失效，请重新测试主机连接', 'error');
    try { cfg = await ensureSavedHostConnection(AppState.activeHostId); } catch (error) { return showToast(error.message, 'error'); }
  }
  const baseCfg = cfg === AppState.sshConfig ? { ...cfg, name: $('#sshHostName')?.value.trim() || '' } : { ...cfg };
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

// The multi-session lifecycle is centralized here so all terminal actions share the same status model.
async function connectSession(session) {
  session.status = session.reconnectAttempts ? 'reconnecting' : 'connecting'; session.failed = false; updateTerminalButtons();
  if (session.cfg.hostId) {
    try { session.cfg.connectionTicket = await HostStore.issueTicket(session.cfg.hostId, 'terminal'); }
    catch (error) { session.status = 'error'; session.failed = true; session.manual = true; showToast(error.message, 'error'); updateTerminalButtons(); return; }
  } else if (!isConnectionTicketFresh()) {
    if (!AppState.activeHostId) { session.status = 'error'; session.failed = true; session.manual = true; showToast('SSH 连接票据已失效，请重新测试主机连接', 'error'); updateTerminalButtons(); return; }
    try {
      const refreshed = await ensureSavedHostConnection(AppState.activeHostId);
      if (refreshed.host !== session.cfg.host || refreshed.username !== session.cfg.username) throw new Error('当前已验证主机与终端会话不一致');
      session.cfg.connectionTicket = AppState.connectionTicket;
    } catch (error) { session.status = 'error'; session.failed = true; session.manual = true; showToast(error.message, 'error'); updateTerminalButtons(); return; }
  }
  if (!session.cfg.hostId && AppState.sshConfig.host === session.cfg.host && AppState.sshConfig.username === session.cfg.username) session.cfg.connectionTicket = AppState.connectionTicket;
  let ticket;
  try { ticket = (await http.post('/api/ws-ticket', {})).ticket; } catch (error) { session.status = 'error'; session.failed = true; session.manual = true; showToast(error.message, 'error'); TerminalTabs.close(session.id); return; }
  if (!AppState.isAuthenticated || session.manual || !TerminalTabs.sessions.includes(session)) return;
  session.ws = new WebSocket(getWsUrl(ticket));
  session.ws.onopen = () => {
    if (!AppState.isAuthenticated || session.manual || !TerminalTabs.sessions.includes(session)) { session.ws.close(); return; }
    session.ws.send(JSON.stringify({ type: 'init', hostId: session.cfg.hostId, connectionTicket: session.cfg.connectionTicket }));
  };
  session.ws.onmessage = event => { try { const message = JSON.parse(event.data); if (message.type === 'output') session.term.write(message.data); if (message.type === 'pong') session.lastPong = Date.now(); if (message.type === 'connected') { session.status = 'connected'; session.reconnectAttempts = 0; session.term.writeln(`\x1b[32m✅ ${message.message}\x1b[0m\r\n`); startSessionHeartbeat(session); updateTerminalButtons(); } if (message.type === 'error') { session.status = 'error'; session.failed = true; session.manual = true; session.term.writeln(`\r\n\x1b[31m❌ ${message.message}\x1b[0m\r\n`); showToast(message.message, 'error'); updateTerminalButtons(); session.ws.close(1011, 'SSH session failed'); } if (message.type === 'closed') { session.status = 'error'; session.failed = true; session.manual = true; session.term.writeln(`\r\n\x1b[33m⚠ ${message.message || '连接已关闭'}\x1b[0m\r\n`); updateTerminalButtons(); session.ws.close(1000, 'SSH shell closed'); } } catch { session.term.write(event.data); } };
  session.ws.onerror = () => { session.status = 'error'; session.failed = true; session.manual = true; session.term.writeln('\r\n\x1b[31m连接失败，凭据或网络状态可能已变化。可查看输出后手动重连。\x1b[0m\r\n'); showToast('SSH 连接失败，可在终端工具栏手动重连', 'error'); updateTerminalButtons(); };
  session.ws.onclose = () => { if (session.heartbeat) { clearInterval(session.heartbeat); session.heartbeat = null; } session.ws = null; if (!session.failed) { session.status = 'reconnecting'; updateTerminalButtons(); scheduleSessionReconnect(session); } else updateTerminalButtons(); };
}
