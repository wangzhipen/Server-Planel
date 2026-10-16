// Browser RDP viewer. The Panel bridges the Guacamole tunnel to guacd, which
// connects to the host's RDP service through the Agent tunnel; credentials
// were sent with the desktop session request and never appear in this URL.

import { textKeysyms } from "./keysyms";

export interface RDPHandle {
  disconnect(): void;
  sendCtrlAltDel(): void;
  sendText(text: string): void;
  /** Types the text as key presses (works where pasting does not, such as a sign-in screen). */
  typeText(text: string): void;
  setViewOnly(value: boolean): void;
  setScaled(value: boolean): void;
  screenshot(): string | null;
}

export interface RDPOptions {
  container: HTMLElement;
  url: string;
  width: number;
  height: number;
  security?: string;
  onConnected(width: number, height: number): void;
  onClosed(): void;
  onError(message: string): void;
  onClipboard(text: string): void;
}

const CONNECTED = 3;
const DISCONNECTED = 5;
const KEY_CONTROL = 0xffe3;
const KEY_ALT = 0xffe9;
const KEY_DELETE = 0xffff;

export async function openRDP(options: RDPOptions): Promise<RDPHandle> {
  const Guacamole = (await import("guacamole-common-js")).default;
  const tunnel = new Guacamole.WebSocketTunnel(options.url);
  const client = new Guacamole.Client(tunnel);
  const display = client.getDisplay();
  const element = display.getElement();
  const host = document.createElement("div");
  host.tabIndex = 0;
  host.className = "outline-none";
  host.style.width = "100%";
  host.style.height = "100%";
  host.style.display = "flex";
  host.style.alignItems = "center";
  host.style.justifyContent = "center";
  host.style.overflow = "auto";
  host.appendChild(element);
  options.container.replaceChildren(host);

  let viewOnly = false;
  let scaled = true;
  let closed = false;
  let connected = false;
  let resizeTimer = 0;
  let lastSize = "";
  // In "fit" mode the remote desktop follows the viewer's size (window,
  // fullscreen) through RDP display-update, so the whole screen is visible
  // at 1:1 instead of being shrunk.
  const follow = () => {
    window.clearTimeout(resizeTimer);
    resizeTimer = window.setTimeout(() => {
      if (!connected || !scaled || closed) return;
      const width = Math.max(800, Math.min(3840, Math.floor(host.clientWidth / 2) * 2));
      const height = Math.max(600, Math.min(2160, Math.floor(host.clientHeight / 2) * 2));
      const size = `${width}x${height}`;
      if (size === lastSize || !host.clientWidth || !host.clientHeight) return;
      lastSize = size;
      client.sendSize(width, height);
    }, 500);
  };
  const fit = () => {
    const width = display.getWidth();
    const height = display.getHeight();
    if (!width || !height) return;
    const scale = scaled ? Math.min(host.clientWidth / width, host.clientHeight / height, 1) : 1;
    display.scale(scale > 0 ? scale : 1);
  };
  display.onresize = () => fit();
  const observer = new ResizeObserver(() => { fit(); follow(); });
  observer.observe(host);

  const mouse = new Guacamole.Mouse(element);
  mouse.onEach(["mousedown", "mouseup", "mousemove"], (event) => {
    if (viewOnly) return;
    host.focus();
    client.sendMouseState(event.state, true);
  });
  const keyboard = new Guacamole.Keyboard(host);
  keyboard.onkeydown = (keysym) => { if (!viewOnly) client.sendKeyEvent(1, keysym); return false; };
  keyboard.onkeyup = (keysym) => { if (!viewOnly) client.sendKeyEvent(0, keysym); };

  client.onclipboard = (stream, mimetype) => {
    if (!/^text\//.test(mimetype)) return;
    const reader = new Guacamole.StringReader(stream);
    let text = "";
    reader.ontext = (chunk) => { text += chunk; };
    reader.onend = () => options.onClipboard(text);
  };
  const finish = () => {
    if (closed) return;
    closed = true;
    connected = false;
    window.clearTimeout(resizeTimer);
    observer.disconnect();
    keyboard.reset();
    options.onClosed();
  };
  client.onerror = (status) => options.onError(status.message || `RDP error ${status.code}`);
  tunnel.onerror = (status) => options.onError(status.message || `RDP tunnel error ${status.code}`);
  client.onstatechange = (state) => {
    if (state === CONNECTED) {
      connected = true;
      lastSize = `${Math.round(options.width)}x${Math.round(options.height)}`;
      follow();
      host.focus();
      options.onConnected(display.getWidth(), display.getHeight());
      fit();
    }
    if (state === DISCONNECTED) finish();
  };
  const params = new URLSearchParams({
    width: String(Math.round(options.width)),
    height: String(Math.round(options.height)),
    dpi: String(Math.round(96 * Math.min(window.devicePixelRatio || 1, 2))),
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "",
  });
  if (options.security) params.set("security", options.security);
  client.connect(params.toString());

  return {
    disconnect: () => { client.disconnect(); finish(); },
    sendCtrlAltDel: () => {
      for (const key of [KEY_CONTROL, KEY_ALT, KEY_DELETE]) client.sendKeyEvent(1, key);
      for (const key of [KEY_DELETE, KEY_ALT, KEY_CONTROL]) client.sendKeyEvent(0, key);
    },
    sendText: (text) => {
      const writer = new Guacamole.StringWriter(client.createClipboardStream("text/plain"));
      writer.sendText(text);
      writer.sendEnd();
    },
    typeText: (text) => {
      for (const key of textKeysyms(text)) { client.sendKeyEvent(1, key); client.sendKeyEvent(0, key); }
    },
    setViewOnly: (value) => { viewOnly = value; },
    setScaled: (value) => { scaled = value; fit(); follow(); },
    screenshot: () => { try { return display.flatten().toDataURL("image/png"); } catch { return null; } },
  };
}
