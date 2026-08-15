(() => {
  const query = new URLSearchParams(location.search); const protocol = query.get('protocol') || 'vnc'; const wsPath = query.get('ws');
  const status = document.querySelector('#status'); const canvas = document.querySelector('#screen'); const ctx = canvas.getContext('2d');
  document.querySelector('#protocol').textContent = protocol.toUpperCase();
  document.querySelector('#fit').onclick = () => { canvas.style.width = '100%'; canvas.style.height = '100%'; };
  document.querySelector('#full').onclick = () => document.documentElement.requestFullscreen?.();
  if (!wsPath) { status.textContent = '缺少 Agent 隧道地址'; return; }
  const ws = new WebSocket(new URL(wsPath, location.href)); ws.binaryType = 'arraybuffer';
  ws.onopen = () => { status.textContent = 'Agent 隧道已连接，等待桌面服务握手'; };
  ws.onclose = () => { status.textContent = '已断开'; };
  ws.onerror = () => { status.textContent = '连接失败'; };
  ws.onmessage = event => { if (typeof event.data === 'string') return; const bytes = new Uint8Array(event.data); status.textContent = `桌面数据已连接 (${bytes.byteLength} bytes)`; /* RFB/RDP decoding belongs to the protocol renderer; bytes stay on the authenticated tunnel. */ };
})();
