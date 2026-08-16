// V4 terminal runtime is limited to xterm rendering and WSS transport.
(() => {
  const container = document.querySelector('[data-v4-terminal]');
  if (!container || !window.Terminal || !window.FitAddon) return;
  const hostId = container.dataset.hostId;
  const terminalUrl = container.dataset.terminalUrl;
  const transport = container.dataset.terminalTransport;
  const status = document.querySelector('[data-v4-terminal-status]');
  const reconnect = document.querySelector('[data-v4-terminal-reconnect]');
  let socket;
  const terminal = new window.Terminal({ cursorBlink: true, fontSize: 14, fontFamily: 'Cascadia Code, Consolas, monospace', theme: { background: '#1a1b26', foreground: '#a9b1d6', cursor: '#c0caf5' }, scrollback: 5000 });
  const fit = new window.FitAddon.FitAddon();
  terminal.loadAddon(fit); terminal.open(container); fit.fit();
  const setStatus = (text, state) => { status.textContent = text; status.dataset.state = state; };
  const sendResize = () => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'resize', cols: terminal.cols, rows: terminal.rows })); };
  const connect = () => {
    if (socket?.readyState === WebSocket.OPEN || socket?.readyState === WebSocket.CONNECTING) return;
    setStatus('\u6b63\u5728\u8fde\u63a5', 'pending');
    const scheme = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const endpoint = new URL(terminalUrl, location.origin);
    endpoint.protocol = scheme;
    if (transport === 'direct') { endpoint.searchParams.set('cols', terminal.cols); endpoint.searchParams.set('rows', terminal.rows); }
    socket = new WebSocket(endpoint);
    socket.onopen = () => { if (transport === 'direct') setStatus('\u5df2\u8fde\u63a5', 'connected'); terminal.focus(); sendResize(); };
    socket.onmessage = (event) => {
      try {
        const message = JSON.parse(event.data);
        if (message.type === 'opened') setStatus('\u5df2\u8fde\u63a5', 'connected');
        if (message.type === 'output') terminal.write(message.data);
        if (message.type === 'data' && typeof message.payload === 'string') terminal.write(message.payload);
        if (message.type === 'error') { terminal.writeln(`\r\n${message.error || '\u7ec8\u7aef\u4f1a\u8bdd\u5931\u8d25'}`); setStatus('\u8fde\u63a5\u5931\u8d25', 'error'); }
      } catch { terminal.write(event.data); }
    };
    socket.onclose = () => setStatus('\u5df2\u65ad\u5f00', 'disconnected');
    socket.onerror = () => setStatus('\u8fde\u63a5\u5931\u8d25', 'error');
  };
  terminal.onData((data) => { if (socket?.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: 'input', data })); });
  window.addEventListener('resize', () => { fit.fit(); sendResize(); });
  reconnect?.addEventListener('click', connect);
  if (hostId) connect();
})();
