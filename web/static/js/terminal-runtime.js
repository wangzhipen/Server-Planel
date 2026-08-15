// V4 terminal runtime is intentionally limited to xterm rendering and WSS transport.
(() => {
  const container = document.querySelector('[data-v4-terminal]');
  if (!container || !window.Terminal || !window.FitAddon) return;
  const hostId = container.dataset.hostId;
  const status = document.querySelector('[data-v4-terminal-status]');
  const reconnect = document.querySelector('[data-v4-terminal-reconnect]');
  if (!hostId) return;

  let socket;
  const terminal = new window.Terminal({
    cursorBlink: true,
    fontSize: 14,
    fontFamily: 'Cascadia Code, Consolas, monospace',
    theme: { background: '#1a1b26', foreground: '#a9b1d6', cursor: '#c0caf5' },
    scrollback: 5000
  });
  const fit = new window.FitAddon.FitAddon();
  terminal.loadAddon(fit);
  terminal.open(container);
  fit.fit();

  const setStatus = (text, state) => {
    status.textContent = text;
    status.dataset.state = state;
  };
  const sendResize = () => {
    if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'resize', cols: terminal.cols, rows: terminal.rows }));
  };
  const connect = () => {
    if (socket?.readyState === WebSocket.OPEN || socket?.readyState === WebSocket.CONNECTING) return;
    setStatus('正在连接', 'pending');
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
    socket = new WebSocket(`${scheme}//${location.host}/ws/v4/terminal?hostId=${encodeURIComponent(hostId)}&cols=${terminal.cols}&rows=${terminal.rows}`);
    socket.onopen = () => { setStatus('已连接', 'connected'); terminal.focus(); sendResize(); };
    socket.onmessage = (event) => {
      try {
        const message = JSON.parse(event.data);
        if (message.type === 'output') terminal.write(message.data);
      } catch { terminal.write(event.data); }
    };
    socket.onclose = () => setStatus('已断开', 'disconnected');
    socket.onerror = () => setStatus('连接失败', 'error');
  };
  terminal.onData((data) => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'input', data })); });
  window.addEventListener('resize', () => { fit.fit(); sendResize(); });
  reconnect?.addEventListener('click', connect);
  connect();
})();
