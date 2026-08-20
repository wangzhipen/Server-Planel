// V4 terminal runtime renders xterm inside the original .terminal-session-pane
// and keeps the Go-owned WebSocket transport contract:
//   [data-v4-terminal] pane with data-host-id / data-terminal-url / data-terminal-transport
//   [data-v4-terminal-status] status capsule (also keeps its data-state attribute)
//   [data-v4-terminal-reconnect] toolbar action
// Toolbar parity with js/terminal.js: disconnect / clear / copy / fullscreen.
(() => {
  const pane = document.querySelector('[data-v4-terminal]');
  if (!pane || !window.Terminal || !window.FitAddon) return;
  const hostId = pane.dataset.hostId;
  const terminalUrl = pane.dataset.terminalUrl;
  const transport = pane.dataset.terminalTransport;
  const container = pane.closest('.terminal-container') || pane.parentElement;
  const status = document.querySelector('[data-v4-terminal-status]');
  const contextState = document.querySelector('[data-v4-terminal-context-state]');
  const buttons = {
    reconnect: document.querySelector('[data-v4-terminal-reconnect]'),
    disconnect: document.querySelector('[data-v4-terminal-disconnect]'),
    clear: document.querySelector('[data-v4-terminal-clear]'),
    copy: document.querySelector('[data-v4-terminal-copy]'),
    fullscreen: document.querySelector('[data-v4-terminal-fullscreen]'),
  };
  let socket;
  let state = '';

  const terminal = new window.Terminal({
    cursorBlink: true,
    fontSize: 14,
    fontFamily: "'Fira Code', 'Cascadia Code', 'JetBrains Mono', monospace",
    theme: { background: '#1a1b26', foreground: '#a9b1d6', cursor: '#c0caf5', selectionBackground: '#33467c' },
    scrollback: 5000,
  });
  const fit = new window.FitAddon.FitAddon();
  terminal.loadAddon(fit);
  terminal.open(pane);
  fit.fit();

  const toast = (message, type) => {
    const holder = document.querySelector('#toastContainer');
    if (!holder) return;
    const item = document.createElement('div');
    item.className = `toast ${type || 'info'}`;
    item.textContent = message;
    holder.appendChild(item);
    setTimeout(() => item.remove(), 3000);
  };

  const updateButtons = () => {
    const connected = socket?.readyState === WebSocket.OPEN;
    if (buttons.disconnect) buttons.disconnect.disabled = !connected;
    if (buttons.clear) buttons.clear.disabled = !connected;
    if (buttons.copy) buttons.copy.disabled = !connected || !terminal.hasSelection();
    if (buttons.reconnect) buttons.reconnect.disabled = state === 'connecting';
  };

  const setStatus = (text, nextState) => {
    state = nextState;
    if (status) {
      status.textContent = text;
      status.className = `terminal-status${nextState ? ` ${nextState}` : ''}`;
      status.dataset.state = nextState || '';
    }
    if (contextState) {
      contextState.textContent = nextState === 'connected' ? '已就绪' : nextState === 'error' ? '连接失败' : '等待连接';
      contextState.className = `terminal-context-state${nextState === 'connected' || nextState === 'error' ? ` ${nextState}` : ''}`;
    }
    updateButtons();
  };

  const sendResize = () => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'resize', cols: terminal.cols, rows: terminal.rows })); };

  const connect = () => {
    if (socket?.readyState === WebSocket.OPEN || socket?.readyState === WebSocket.CONNECTING) return;
    setStatus('连接中', 'connecting');
    terminal.writeln('\u001b[33m⏳ 正在连接...\u001b[0m');
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const endpoint = new URL(terminalUrl, location.origin);
    endpoint.protocol = scheme;
    if (transport === 'direct') { endpoint.searchParams.set('cols', terminal.cols); endpoint.searchParams.set('rows', terminal.rows); }
    socket = new WebSocket(endpoint);
    socket.onopen = () => { if (transport === 'direct') setStatus('已连接', 'connected'); terminal.focus(); sendResize(); };
    socket.onmessage = (event) => {
      try {
        const message = JSON.parse(event.data);
        if (message.type === 'opened') setStatus('已连接', 'connected');
        if (message.type === 'output') terminal.write(message.data);
        if (message.type === 'data' && typeof message.payload === 'string') terminal.write(message.payload);
        if (message.type === 'error') { terminal.writeln(`\r\n${message.error || '终端会话失败'}`); setStatus('连接失败', 'error'); }
      } catch { terminal.write(event.data); }
    };
    socket.onclose = () => setStatus('已断开', 'disconnected');
    socket.onerror = () => setStatus('连接失败', 'error');
  };

  buttons.reconnect?.addEventListener('click', connect);

  buttons.disconnect?.addEventListener('click', () => {
    if (!socket || socket.readyState === WebSocket.CLOSED) return;
    terminal.writeln('\r\n\u001b[33m已手动断开\u001b[0m');
    socket.close();
  });

  buttons.clear?.addEventListener('click', () => { terminal.clear(); terminal.focus(); });

  buttons.copy?.addEventListener('click', async () => {
    if (!terminal.hasSelection()) { toast('请先选择终端输出', 'info'); return; }
    try {
      await navigator.clipboard.writeText(terminal.getSelection());
      terminal.clearSelection();
      toast('终端内容已复制', 'success');
    } catch {
      toast('复制失败，请检查浏览器权限', 'error');
    }
  });

  buttons.fullscreen?.addEventListener('click', () => {
    if (!container) return;
    if (document.fullscreenElement) document.exitFullscreen?.();
    else container.requestFullscreen?.();
  });
  document.addEventListener('fullscreenchange', () => { fit.fit(); sendResize(); });

  terminal.onData((data) => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'input', data })); });
  terminal.onSelectionChange(updateButtons);
  window.addEventListener('resize', () => { fit.fit(); sendResize(); });
  if (hostId) connect();
})();
