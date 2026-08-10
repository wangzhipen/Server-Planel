/** 终端会话标签基础管理，最多保留配置数量的并行会话。 */
const TerminalTabs = {
  sessions: [], activeId: null,
  create(cfg) {
    if (this.sessions.length >= APP_CONFIG.terminal.maxSessions) throw new Error(`最多同时打开 ${APP_CONFIG.terminal.maxSessions} 个会话`);
    const session = { id: uid(), cfg: { ...cfg }, term: null, fitAddon: null, ws: null, heartbeat: null, lastPong: 0, reconnectAttempts: 0, reconnectTimer: null, manual: false, failed: false, status: 'connecting' };
    this.sessions.push(session); this.activeId = session.id; this.render(); return session;
  },
  active() { return this.sessions.find(item => item.id === this.activeId) || null; },
  activate(id) { if (!this.sessions.some(item => item.id === id)) return; this.activeId = id; this.render(); const session = this.active(); session?.fitAddon?.fit(); updateTerminalButtons(); },
  close(id) { const session = this.sessions.find(item => item.id === id); if (!session) return; const index = this.sessions.indexOf(session); const wasActive = session.id === this.activeId; session.manual = true; if (session.reconnectTimer) clearTimeout(session.reconnectTimer); if (session.heartbeat) clearInterval(session.heartbeat); session.ws?.close(); session.term?.dispose(); document.querySelector(`[data-terminal-pane="${id}"]`)?.remove(); this.sessions = this.sessions.filter(item => item.id !== id); if (wasActive) this.activeId = this.sessions[Math.min(index, this.sessions.length - 1)]?.id || null; this.render(); updateTerminalButtons(); },
  render() { const container = $('#terminalTabs'); if (!container) return; container.innerHTML = this.sessions.map((session, index) => `<button class="terminal-tab ${session.id === this.activeId ? 'active' : ''}" data-session-id="${session.id}"><i class="terminal-tab-dot ${escapeHtml(session.status || 'connecting')}"></i><span>${escapeHtml(session.cfg.name || session.cfg.host || `会话 ${index + 1}`)}</span><b data-close-session="${session.id}" title="关闭会话">×</b></button>`).join(''); document.querySelectorAll('.terminal-session-pane').forEach(pane => { pane.style.display = pane.dataset.terminalPane === this.activeId ? 'block' : 'none'; }); container.querySelectorAll('.terminal-tab').forEach(button => button.addEventListener('click', event => { if (event.target.dataset.closeSession) this.close(event.target.dataset.closeSession); else this.activate(button.dataset.sessionId); })); }
};
