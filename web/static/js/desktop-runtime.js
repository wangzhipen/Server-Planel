(() => {
  const root = document.querySelector('[data-v4-desktop]');
  if (!root?.dataset.hostId) return;
  const status = root.querySelector('[data-desktop-status]');
  const detail = root.querySelector('[data-desktop-capability]');
  const protocol = root.querySelector('[data-desktop-protocol]');
  const frame = root.querySelector('[data-desktop-frame]');
  const detect = async () => {
    const response = await fetch(`/api/v4/remote-desktop/${encodeURIComponent(root.dataset.hostId)}/capability`, { credentials: 'same-origin' });
    const body = await response.json();
    if (!response.ok) throw new Error(body.message || 'capability failed');
    const capability = body.capability || body;
    const supported = capability.Supported ?? capability.supported;
    const protocols = capability.AvailableProtocols || capability.availableProtocols || [];
    status.textContent = supported ? '\u5df2\u5c31\u7eea' : '\u4e0d\u652f\u6301';
    detail.textContent = `RDP: ${protocols.includes('rdp') ? 'ready' : 'unavailable'} / VNC: ${protocols.includes('vnc') ? 'ready' : 'unavailable'}`;
  };
  root.querySelector('[data-desktop-connect]').addEventListener('click', async () => {
    status.textContent = '\u6b63\u5728\u8fde\u63a5';
    try {
      const response = await fetch('/api/v4/remote-desktop/connect', { method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ hostId: root.dataset.hostId, protocol: protocol.value }) });
      const body = await response.json(); if (!response.ok) throw new Error(body.message || 'connect failed');
      const renderer = new URL('/static/remote-desktop.html', location.origin); renderer.searchParams.set('protocol', body.protocol); renderer.searchParams.set('ws', body.url);
      frame.src = renderer.toString(); frame.style.display = 'block'; status.textContent = '\u6e32\u67d3\u5668\u5df2\u6253\u5f00';
    } catch (error) { status.textContent = error.message; }
  });
  detect().catch((error) => { status.textContent = error.message; });
})();
