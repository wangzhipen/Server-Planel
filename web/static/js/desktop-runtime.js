import RFB from '../vendor/novnc/core/rfb.js?v=phase3-final';

(() => {
  const root = document.querySelector('[data-v4-desktop]');
  if (!root?.dataset.hostId) return;
  const status = root.querySelector('[data-desktop-status]');
  const detail = root.querySelector('[data-desktop-capability]');
  const protocol = root.querySelector('[data-desktop-protocol]');
  const password = root.querySelector('[data-desktop-password]');
  const frame = root.querySelector('[data-desktop-frame]');
  const viewport = root.querySelector('[data-desktop-viewport]');
  const screen = root.querySelector('[data-desktop-screen]');
  let rfb = null;
  let sessionPassword = '';
  let awaitingCredentials = false;

  const setStatus = value => { status.textContent = value; };
  const clearSession = () => {
    sessionPassword = '';
    awaitingCredentials = false;
    password.value = '';
  };
  const disconnect = (message = '远程桌面已断开') => {
    if (rfb) { rfb.disconnect(); rfb = null; }
    if (frame) frame.hidden = true;
    clearSession();
    if (message) setStatus(message);
  };
  const connect = async () => {
    setStatus('正在连接');
    try {
      const response = await fetch('/api/v4/remote-desktop/connect', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ hostId: root.dataset.hostId, protocol: protocol.value }),
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.message || '远程桌面连接失败');
      if (rfb) rfb.disconnect();
      const socket = new URL(body.url, location.origin);
      socket.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
      sessionPassword = password.value;
      password.value = '';
      frame.hidden = false;
      const activeRFB = new RFB(screen, socket.toString(), { credentials: { password: sessionPassword } });
      rfb = activeRFB;
      activeRFB.scaleViewport = true;
      activeRFB.resizeSession = false;
      activeRFB.showDotCursor = true;
      activeRFB.addEventListener('connect', () => setStatus(`已连接: ${activeRFB.desktopName || '远程桌面'}`));
      activeRFB.addEventListener('credentialsrequired', () => {
        awaitingCredentials = true;
        setStatus('请输入 VNC 密码后连接');
        password.focus();
      });
      activeRFB.addEventListener('disconnect', event => {
        if (rfb !== activeRFB) return;
        rfb = null;
        if (frame) frame.hidden = true;
        clearSession();
        setStatus(`连接已断开${event.detail?.clean ? '' : '，请重试'}`);
      });
    } catch (error) {
      setStatus(error.message);
    }
  };

  const capability = async () => {
    const response = await fetch(`/api/v4/remote-desktop/${encodeURIComponent(root.dataset.hostId)}/capability`, { credentials: 'same-origin' });
    const body = await response.json();
    if (!response.ok) throw new Error(body.message || '能力检测失败');
    const value = body.capability || body;
    const protocols = value.AvailableProtocols || value.availableProtocols || [];
    setStatus((value.Supported ?? value.supported) ? '已就绪' : '不支持');
    detail.textContent = `RDP: ${protocols.includes('rdp') ? 'ready' : 'unavailable'} / VNC: ${protocols.includes('vnc') ? 'ready' : 'unavailable'}`;
  };

  root.querySelector('[data-desktop-connect]')?.addEventListener('click', () => {
    if (rfb && awaitingCredentials) {
      sessionPassword = password.value || sessionPassword;
      rfb.sendCredentials({ password: sessionPassword });
      password.value = '';
      awaitingCredentials = false;
      return;
    }
    connect();
  });
  root.querySelector('[data-desktop-reconnect]')?.addEventListener('click', connect);
  root.querySelector('[data-desktop-disconnect]')?.addEventListener('click', () => disconnect());
  root.querySelector('[data-desktop-fit]')?.addEventListener('click', () => { if (rfb) rfb.scaleViewport = true; });
  root.querySelector('[data-desktop-fullscreen]')?.addEventListener('click', () => document.fullscreenElement ? document.exitFullscreen() : viewport.requestFullscreen());
  password?.addEventListener('keydown', event => { if (event.key === 'Enter') root.querySelector('[data-desktop-connect]')?.click(); });
  window.addEventListener('beforeunload', () => { sessionPassword = ''; disconnect(''); });
  capability().catch(error => setStatus(error.message));
})();
