import RFB from '../vendor/novnc/core/rfb.js?v=phase3-final';

(() => {
  const root = document.querySelector('[data-v4-desktop]');
  if (!root) return;
  const status = root.querySelector('[data-desktop-status]');
  const detail = root.querySelector('[data-desktop-capability]');
  if (!root.dataset.hostId) {
    // The template renders the toolbar even when no host is selected; give a
    // real hint instead of leaving the badge stuck on "正在检测".
    if (status) { status.textContent = '请先选择服务器'; status.dataset.state = 'warn'; }
    if (detail) detail.textContent = '未选择主机：请在顶部选择一台已授权主机后再连接远程桌面。';
    return;
  }
  const protocol = root.querySelector('[data-desktop-protocol]');
  const password = root.querySelector('[data-desktop-password]');
  const vncCredential = root.querySelector('[data-desktop-vnc-credential]');
  const rdpCredential = root.querySelector('[data-desktop-rdp-credential]');
  const rdpUsername = root.querySelector('[data-desktop-rdp-username]');
  const rdpPassword = root.querySelector('[data-desktop-rdp-password]');
  const rdpDomain = root.querySelector('[data-desktop-rdp-domain]');
  const frame = root.querySelector('[data-desktop-frame]');
  const viewport = root.querySelector('[data-desktop-viewport]');
  const screen = root.querySelector('[data-desktop-screen]');
  let rfb = null;
  let sessionPassword = '';
  let awaitingCredentials = false;
  let desktopSessionId = '';
  let desktopCapability = null;

  const setStatus = (value, state = 'info') => {
    if (!status) return;
    status.textContent = value;
    status.dataset.state = state;
  };
  // "fit" scales the framebuffer to the visible area; "actual" keeps native
  // pixel size and lets the noVNC screen container scroll.
  const setDisplayMode = mode => {
    if (frame) frame.classList.toggle('is-actual', mode === 'actual');
    if (rfb) rfb.scaleViewport = mode !== 'actual';
  };
  const clearSession = () => {
    sessionPassword = '';
    awaitingCredentials = false;
    if (password) password.value = '';
    if (rdpUsername) rdpUsername.value = '';
    if (rdpPassword) rdpPassword.value = '';
    if (rdpDomain) rdpDomain.value = '';
  };
  const selectedProtocol = () => {
    if (protocol && protocol.value !== 'auto') return protocol.value;
    const preferred = desktopCapability?.PreferredProtocol || desktopCapability?.preferredProtocol || 'auto';
    const available = desktopCapability?.AvailableProtocols || desktopCapability?.availableProtocols || [];
    if (preferred !== 'vnc' && available.includes('vnc')) return 'vnc';
    return preferred;
  };
  const syncCredentials = () => {
    const selected = selectedProtocol();
    const isRDP = selected === 'rdp';
    if (vncCredential) vncCredential.hidden = isRDP;
    if (rdpCredential) rdpCredential.hidden = !isRDP;
  };
  const closeDesktopSession = () => {
    const id = desktopSessionId;
    desktopSessionId = '';
    if (id) {
      void serverPanelApi.fetch(`/api/v4/remote-desktop/sessions/${encodeURIComponent(id)}`, {
        method: 'DELETE', credentials: 'same-origin', keepalive: true,
      });
    }
  };
  const disconnect = (message = '远程桌面已断开', state = 'info') => {
    if (rfb) { rfb.disconnect(); rfb = null; }
    closeDesktopSession();
    if (frame) frame.hidden = true;
    clearSession();
    if (message) setStatus(message, state);
  };
  const connect = async () => {
    setStatus('正在连接', 'info');
    try {
      const selected = selectedProtocol();
      if (selected === 'rdp') {
        clearSession();
        setStatus('RDP 浏览器渲染器尚未配置，连接已安全拒绝', 'error');
        return;
      }
      if (selected !== 'vnc') {
        setStatus('远程桌面协议不可用', 'error');
        return;
      }
      const response = await serverPanelApi.fetch('/api/v4/remote-desktop/connect', {
        method: 'POST', credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ hostId: root.dataset.hostId, protocol: protocol.value }),
      });
      const body = await response.json();
      if (!response.ok) throw new Error(body.message || '远程桌面连接失败');
      if (rfb) rfb.disconnect();
      desktopSessionId = new URL(body.url, location.origin).searchParams.get('desktopSessionId') || '';
      const socket = new URL(body.url, location.origin);
      socket.protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
      sessionPassword = password?.value || '';
      if (password) password.value = '';
      frame.hidden = false;
      frame.classList.remove('is-actual');
      const activeRFB = new RFB(screen, socket.toString(), { credentials: { password: sessionPassword } });
      rfb = activeRFB;
      activeRFB.scaleViewport = true;
      activeRFB.resizeSession = false;
      activeRFB.showDotCursor = true;
      activeRFB.addEventListener('connect', () => setStatus(`已连接: ${activeRFB.desktopName || '远程桌面'}`, 'ok'));
      activeRFB.addEventListener('credentialsrequired', () => {
        awaitingCredentials = true;
        setStatus('请输入 VNC 密码后连接', 'warn');
        password?.focus();
      });
      activeRFB.addEventListener('disconnect', event => {
        if (rfb !== activeRFB) return;
        rfb = null;
        closeDesktopSession();
        if (frame) frame.hidden = true;
        clearSession();
        const clean = Boolean(event.detail?.clean);
        setStatus(`连接已断开${clean ? '' : '，请重试'}`, clean ? 'info' : 'error');
      });
    } catch (error) {
      closeDesktopSession();
      setStatus(error.message, 'error');
    }
  };

  const capability = async () => {
    const response = await serverPanelApi.fetch(`/api/v4/remote-desktop/${encodeURIComponent(root.dataset.hostId)}/capability`, { credentials: 'same-origin' });
    const body = await response.json();
    if (!response.ok) throw new Error(body.message || '能力检测失败');
    const value = body.capability || body;
    desktopCapability = value;
    const protocols = value.AvailableProtocols || value.availableProtocols || [];
    if (protocol) {
      for (const option of protocol.options) {
        if (option.value !== 'auto') option.disabled = !protocols.includes(option.value);
      }
      if (protocol.selectedOptions[0]?.disabled) protocol.value = 'auto';
    }
    syncCredentials();
    const supported = value.Supported ?? value.supported;
    setStatus(supported ? '已就绪' : '不支持', supported ? 'ok' : 'warn');
    if (detail) detail.textContent = `RDP: ${protocols.includes('rdp') ? 'ready' : 'unavailable'} / VNC: ${protocols.includes('vnc') ? 'ready' : 'unavailable'}`;
  };

  root.querySelector('[data-desktop-connect]')?.addEventListener('click', () => {
    if (rfb && awaitingCredentials) {
      sessionPassword = password?.value || sessionPassword;
      rfb.sendCredentials({ password: sessionPassword });
      if (password) password.value = '';
      awaitingCredentials = false;
      return;
    }
    connect();
  });
  root.querySelector('[data-desktop-reconnect]')?.addEventListener('click', connect);
  protocol?.addEventListener('change', syncCredentials);
  root.querySelector('[data-desktop-disconnect]')?.addEventListener('click', () => disconnect());
  root.querySelector('[data-desktop-fit]')?.addEventListener('click', () => setDisplayMode('fit'));
  root.querySelector('[data-desktop-actual]')?.addEventListener('click', () => setDisplayMode('actual'));
  root.querySelector('[data-desktop-fullscreen]')?.addEventListener('click', () => {
    if (document.fullscreenElement) { document.exitFullscreen?.()?.catch?.(() => {}); return; }
    viewport?.requestFullscreen?.()?.catch?.(() => setStatus('当前环境不支持全屏', 'warn'));
  });
  password?.addEventListener('keydown', event => { if (event.key === 'Enter') root.querySelector('[data-desktop-connect]')?.click(); });
  window.addEventListener('beforeunload', () => { sessionPassword = ''; disconnect(''); });
  capability().catch(error => setStatus(error.message, 'error'));
})();
