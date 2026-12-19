// Browser RDP viewer. The Panel bridges the Guacamole tunnel to guacd, which
// connects to the host's RDP service through the Agent tunnel; credentials
// were sent with the desktop session request and never appear in this URL.

import { textKeysyms } from "./keysyms";
import { observeRDPFrame } from "./rdp-frame";

export interface RDPHandle {
  disconnect(): void;
  sendCtrlAltDel(): void;
  /** Presses the keys in order and releases them in reverse (a shortcut). */
  sendKeys(keys: number[]): void;
  sendText(text: string): void;
  /** Types the text as key presses (works where pasting does not, such as a sign-in screen). */
  typeText(text: string): void;
  setViewOnly(value: boolean): void;
  setScaled(value: boolean): void;
  focus(): void;
  screenshot(): string | null;
}

export interface RDPOptions {
  container: HTMLElement;
  url: string;
  width: number;
  height: number;
  security?: string;
  /** fast, balanced (default), best or ultra (lossless); see the bridge's guacd settings. */
  quality?: string;
  /** Stream remote audio (audio/L16) to the browser when enabled. */
  audio?: boolean;
  onConnected(width: number, height: number): void;
  onFirstFrame?(): void;
  onUnstable?(unstable: boolean): void;
  onClosed(): void;
  onError(message: string): void;
  onClipboard(text: string): void;
  onFiles?(files: File[]): void;
  /** Once a second: round trip to the panel (ms, null before the first ping) and frames drawn. */
  onStats?(stats: RDPStats): void;
}

export interface RDPStats { rttMs: number | null; fps: number }

const CONNECTED = 3;
const DISCONNECTED = 5;
const TUNNEL_UNSTABLE = 3;
const TUNNEL_OPEN = 1;

/** Physical pixel dimensions for crisp 2K/4K/HiDPI RDP rendering without double-scaling blur. */
export function rdpPhysicalSize(cssWidth: number, cssHeight: number, dpr = typeof window !== "undefined" ? window.devicePixelRatio || 1 : 1) {
  const effectiveDpr = Math.min(Math.max(dpr || 1, 1), 3);
  const width = Math.max(800, Math.min(3840, Math.floor((cssWidth * effectiveDpr) / 2) * 2));
  const height = Math.max(600, Math.min(2160, Math.floor((cssHeight * effectiveDpr) / 2) * 2));
  const dpi = Math.max(72, Math.min(288, Math.round(96 * effectiveDpr)));
  return { width, height, dpi };
}

export interface PointerCoalescer {
  /** Coalesces high-frequency pointer moves to at most one send per animation frame. */
  move(state: unknown): void;
  /** Sends mouse button transitions immediately, dropping any stale queued move. */
  button(state: unknown): void;
  /** Cancels any queued animation frame without sending. */
  cancel(): void;
}

export function createPointerCoalescer(
  send: (state: unknown) => void,
  schedule: (cb: () => void) => number = (cb) => window.requestAnimationFrame(cb),
  cancelFrame: (id: number) => void = (id) => window.cancelAnimationFrame(id),
): PointerCoalescer {
  let pending: unknown | null = null;
  let frameId = 0;
  const flush = () => {
    frameId = 0;
    if (pending === null) return;
    const state = pending;
    pending = null;
    send(state);
  };
  return {
    move(state) {
      pending = state;
      if (!frameId) frameId = schedule(flush);
    },
    button(state) {
      if (frameId) {
        cancelFrame(frameId);
        frameId = 0;
      }
      pending = null;
      send(state);
    },
    cancel() {
      if (frameId) {
        cancelFrame(frameId);
        frameId = 0;
      }
      pending = null;
    },
  };
}
export const KEY = {
  CONTROL: 0xffe3, ALT: 0xffe9, SHIFT: 0xffe1, SUPER: 0xffeb, DELETE: 0xffff, ESCAPE: 0xff1b,
  TAB: 0xff09, F4: 0xffc1, PRINT: 0xff61, ENTER: 0xff0d,
  R: 0x72, E: 0x65, D: 0x64, L: 0x6c, V: 0x76,
};

type KeyboardLock = { lock?: (keys?: string[]) => Promise<void>; unlock?: () => void };

export async function openRDP(options: RDPOptions): Promise<RDPHandle> {
  const Guacamole = (await import("guacamole-common-js")).default;
  const tunnel = new Guacamole.WebSocketTunnel(options.url);
  // Tolerate 2K/4K keyframe bursts and transient tunnel jitter without premature drop.
  tunnel.receiveTimeout = 30_000;
  tunnel.unstableThreshold = 3_000;
  tunnel.onstatechange = (state: number) => {
    if (state === TUNNEL_UNSTABLE) options.onUnstable?.(true);
    else if (state === TUNNEL_OPEN) options.onUnstable?.(false);
  };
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
  // Touch gestures belong to the remote desktop, not to page scrolling.
  host.style.touchAction = "none";
  host.appendChild(element);
  options.container.replaceChildren(host);

  let viewOnly = false;
  let scaled = true;
  let closed = false;
  const detachFrame = observeRDPFrame(tunnel, display, () => { if (!closed) options.onFirstFrame?.(); });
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
      if (!host.clientWidth || !host.clientHeight) return;
      const { width, height } = rdpPhysicalSize(host.clientWidth, host.clientHeight);
      const size = `${width}x${height}`;
      if (size === lastSize) return;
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

  const pointerSend = (state: unknown) => {
    if (viewOnly || closed) return;
    if (document.activeElement !== host) host.focus({ preventScroll: true });
    client.sendMouseState(state, true);
  };
  const pointerCoalescer = createPointerCoalescer(pointerSend);
  const pointerButton = (event: { state: unknown }) => {
    if (viewOnly || closed) return;
    pointerCoalescer.button(event.state);
  };
  const pointerMove = (event: { state: unknown }) => {
    if (viewOnly || closed) return;
    pointerCoalescer.move(event.state);
  };
  const mouse = new Guacamole.Mouse(element);
  mouse.onEach(["mousedown", "mouseup"], pointerButton);
  mouse.onEach(["mousemove"], pointerMove);
  // Phones and tablets: a tap clicks, a drag moves the pointer with the button held.
  const touch = new Guacamole.Mouse.Touchscreen(element);
  touch.onEach(["mousedown", "mouseup"], pointerButton);
  touch.onEach(["mousemove"], pointerMove);
  // Entering the picture gives it the keyboard, so typing works without a click first.
  host.addEventListener("pointerenter", () => { if (!viewOnly && !closed && document.activeElement?.tagName !== "INPUT" && document.activeElement?.tagName !== "TEXTAREA") host.focus({ preventScroll: true }); });

  const keyboard = new Guacamole.Keyboard(host);
  const held = new Set<number>();
  // Ctrl+V first copies the local clipboard to the host, then presses V, so
  // the host pastes what was just copied here (the browser hands the text
  // over in its paste event).
  let pasteTimer = 0;
  let pasteKeyPending = false;
  const pressV = () => { pasteKeyPending = false; window.clearTimeout(pasteTimer); client.sendKeyEvent(1, KEY.V); client.sendKeyEvent(0, KEY.V); };
  keyboard.onkeydown = (keysym) => {
    if (viewOnly) return false;
    held.add(keysym);
    if ((keysym === KEY.V || keysym === 0x56) && (held.has(KEY.CONTROL) || held.has(0xffe4)) && !held.has(KEY.ALT)) {
      pasteKeyPending = true;
      pasteTimer = window.setTimeout(pressV, 250);
      return true; // let the browser fire its paste event
    }
    client.sendKeyEvent(1, keysym);
    return false;
  };
  keyboard.onkeyup = (keysym) => {
    held.delete(keysym);
    if (viewOnly) return;
    if (keysym === KEY.V || keysym === 0x56) { if (pasteKeyPending) return; }
    client.sendKeyEvent(0, keysym);
  };
  const onPaste = (event: ClipboardEvent) => {
    if (closed || viewOnly || document.activeElement !== host) return;
    const files = Array.from(event.clipboardData?.files || []);
    if (files.length && options.onFiles) {
      event.preventDefault();
      window.clearTimeout(pasteTimer); pasteKeyPending = false;
      releaseHeld(); options.onFiles(files); return;
    }
    const text = event.clipboardData?.getData("text/plain") || "";
    event.preventDefault();
    if (text) sendText(text);
    if (pasteKeyPending) pressV();
  };
  document.addEventListener("paste", onPaste);
  // A focus change (alt-tab away, toolbar click) must not leave a key stuck
  // down on the host.
  const releaseHeld = () => { for (const key of held) client.sendKeyEvent(0, key); held.clear(); keyboard.reset(); };
  host.addEventListener("blur", releaseHeld);

  // In fullscreen, ask the browser to pass Esc, the Windows key, Alt+Tab and
  // similar system shortcuts to the page (Chromium's Keyboard Lock).
  const keyboardLock = (navigator as Navigator & { keyboard?: KeyboardLock }).keyboard;
  const onFullscreen = () => {
    if (!keyboardLock?.lock) return;
    if (document.fullscreenElement && document.fullscreenElement.contains(host)) void keyboardLock.lock().catch(() => undefined);
    else keyboardLock.unlock?.();
  };
  document.addEventListener("fullscreenchange", onFullscreen);

  client.onclipboard = (stream, mimetype) => {
    if (!/^text\//.test(mimetype)) return;
    const reader = new Guacamole.StringReader(stream);
    let text = "";
    reader.ontext = (chunk) => { text += chunk; };
    reader.onend = () => options.onClipboard(text);
  };
  const sendText = (text: string) => {
    const writer = new Guacamole.StringWriter(client.createClipboardStream("text/plain"));
    writer.sendText(text);
    writer.sendEnd();
  };
  let statsTimer: number | undefined;
  const finish = () => {
    detachFrame();
    if (closed) return;
    closed = true;
    connected = false;
    pointerCoalescer.cancel();
    window.clearTimeout(resizeTimer);
    window.clearTimeout(pasteTimer);
    if (statsTimer !== undefined) window.clearInterval(statsTimer);
    observer.disconnect();
    document.removeEventListener("paste", onPaste);
    document.removeEventListener("fullscreenchange", onFullscreen);
    keyboardLock?.unlock?.();
    keyboard.reset();
    options.onClosed();
  };
  client.onerror = (status) => options.onError(status.message || `RDP error ${status.code}`);
  tunnel.onerror = (status) => options.onError(status.message || `RDP tunnel error ${status.code}`);
  client.onstatechange = (state) => {
    if (state === CONNECTED) {
      connected = true;
      lastSize = `${initial.width}x${initial.height}`;
      follow();
      host.focus();
      options.onConnected(display.getWidth(), display.getHeight());
      fit();
    }
    if (state === DISCONNECTED) finish();
  };
  const initial = rdpPhysicalSize(options.width, options.height);
  const params = new URLSearchParams({
    width: String(initial.width),
    height: String(initial.height),
    dpi: String(initial.dpi),
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "",
  });
  if (options.security) params.set("security", options.security);
  if (options.quality) params.set("quality", options.quality);
  if (options.quality === "ultra") params.set("wallpaper", "1");
  if (options.audio) params.set("audio", "1");
  // The tunnel pings the panel every 500 ms with its clock and the panel
  // echoes the ping: the echo's age is the round trip to the panel.
  let socket: WebSocket | null = null;
  const NativeSocket = window.WebSocket;
  class TappedSocket extends NativeSocket {
    constructor(url: string | URL, protocols?: string | string[]) { super(url, protocols); socket = this; }
  }
  window.WebSocket = TappedSocket as typeof WebSocket;
  try { client.connect(params.toString()); } finally { window.WebSocket = NativeSocket; }
  let rtt: number | null = null;
  let frames = 0;
  (socket as WebSocket | null)?.addEventListener("message", (event: MessageEvent) => {
    if (typeof event.data !== "string" || !event.data.startsWith("0.,4.ping,")) return;
    const match = /^0\.,4\.ping,\d+\.(\d+);/.exec(event.data);
    if (match) { const sample = Date.now() - Number(match[1]); if (sample >= 0 && sample < 60_000) rtt = rtt === null ? sample : Math.round(rtt * 0.6 + sample * 0.4); }
  });
  client.onsync = () => { frames++; };
  statsTimer = window.setInterval(() => { if (connected) options.onStats?.({ rttMs: rtt, fps: frames }); frames = 0; }, 1000);

  const sendKeys = (keys: number[]) => {
    if (viewOnly) return;
    for (const key of keys) client.sendKeyEvent(1, key);
    for (const key of [...keys].reverse()) client.sendKeyEvent(0, key);
    host.focus({ preventScroll: true });
  };
  return {
    disconnect: () => { client.disconnect(); finish(); },
    sendCtrlAltDel: () => sendKeys([KEY.CONTROL, KEY.ALT, KEY.DELETE]),
    sendKeys,
    sendText,
    typeText: (text) => {
      for (const key of textKeysyms(text)) { client.sendKeyEvent(1, key); client.sendKeyEvent(0, key); }
    },
    setViewOnly: (value) => { viewOnly = value; if (value) { pointerCoalescer.cancel(); releaseHeld(); } },
    setScaled: (value) => { scaled = value; fit(); follow(); },
    focus: () => host.focus({ preventScroll: true }),
    screenshot: () => { try { return display.flatten().toDataURL("image/png"); } catch { return null; } },
  };
}
