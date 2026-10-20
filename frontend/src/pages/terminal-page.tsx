import { askAI, askPrompts } from "@/lib/ask-ai";
import { forwardRef, useCallback, useEffect, useImperativeHandle, useMemo, useRef, useState } from "react";
import {
  ArrowDown,
  ArrowUp,
  ClipboardCopy,
  ClipboardPaste,
  Download,
  Eraser,
  Loader2,
  Maximize2,
  Minus,
  Plus,
  RefreshCw,
  Search,
  Settings2,
  TerminalSquare,
  Trash2,
  Wifi,
  X,
  XCircle,
  Zap,
  Sparkles,
} from "lucide-react";

import { v8Api, v8TerminalURL } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { terminalOutputFromFrame } from "@/api/terminal";
import { Terminal as XTerm, type ITheme } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { hostAvailabilityMessage, resolveHostAvailability, readHostStatus } from "@/lib/host-availability";
import { useWorkbenchVisible, useWorkbenchFocused } from "@/layouts/workbench-context";
import { v8WebSocketURL } from "@/lib/network";
import { copyText } from "@/lib/clipboard";
import { peekTerminalRun, takeTerminalRun, terminalRunEvent } from "@/lib/terminal-run";
export { copyText };

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}
function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export const terminalThemes: Record<string, { label: [string, string]; theme: ITheme; background: string }> = {
  // Warm stone: the panel's own palette (warm charcoal ground, sage cursor).
  stone: {
    label: ["暖石深色（默认）", "Warm stone dark (default)"],
    background: "#22201c",
    theme: { background: "#22201c", foreground: "#e6e1d6", cursor: "#9cc0aa", cursorAccent: "#22201c", selectionBackground: "#86ab9540", black: "#2f2c27", red: "#e08a7e", green: "#9cc0aa", yellow: "#dcb67a", blue: "#8fb0c8", magenta: "#c7a0b8", cyan: "#8cc4bd", white: "#d9d3c6", brightBlack: "#7c766a", brightRed: "#eba79c", brightGreen: "#b7d4c1", brightYellow: "#e8cb98", brightBlue: "#aac6da", brightMagenta: "#d8b8cc", brightCyan: "#a9d6cf", brightWhite: "#f6f2ea" },
  },
  stoneLight: {
    label: ["暖石浅色", "Warm stone light"],
    background: "#fbfaf7",
    theme: { background: "#fbfaf7", foreground: "#2b2a26", cursor: "#5b7f6a", cursorAccent: "#fbfaf7", selectionBackground: "#5b7f6a33", black: "#2b2a26", red: "#b5483b", green: "#4f7a5f", yellow: "#9a6a1f", blue: "#3f6a8a", magenta: "#8a5a7a", cyan: "#3f7f78", white: "#7c786e", brightBlack: "#5f5b52", brightRed: "#9c3a2e", brightGreen: "#3d6a4e", brightYellow: "#7d5617", brightBlue: "#305a7a", brightMagenta: "#734b66", brightCyan: "#2f6d66", brightWhite: "#a29c90" },
  },
  midnight: {
    label: ["午夜蓝", "Midnight"],
    background: "#0b1020",
    theme: { background: "#0b1020", foreground: "#d7dcf2", cursor: "#a5b4ff", cursorAccent: "#0b1020", selectionBackground: "#4f5bea55", black: "#1b2135", red: "#ff6b81", green: "#4ade80", yellow: "#fbbf24", blue: "#7c9cff", magenta: "#c084fc", cyan: "#22d3ee", white: "#d7dcf2", brightBlack: "#5b6485", brightRed: "#ff8fa0", brightGreen: "#86efac", brightYellow: "#fcd34d", brightBlue: "#a5b4ff", brightMagenta: "#d8b4fe", brightCyan: "#67e8f9", brightWhite: "#ffffff" },
  },
  light: {
    label: ["浅色", "Light"],
    background: "#fbfbfd",
    theme: { background: "#fbfbfd", foreground: "#1f2328", cursor: "#3b5bdb", cursorAccent: "#ffffff", selectionBackground: "#3b5bdb33", black: "#24292f", red: "#cf222e", green: "#116329", yellow: "#9a6700", blue: "#0550ae", magenta: "#8250df", cyan: "#1b7c83", white: "#6e7781", brightBlack: "#57606a", brightRed: "#a40e26", brightGreen: "#1a7f37", brightYellow: "#633c01", brightBlue: "#218bff", brightMagenta: "#a475f9", brightCyan: "#3192aa", brightWhite: "#8c959f" },
  },
  solarized: {
    label: ["Solarized 暗色", "Solarized dark"],
    background: "#002b36",
    theme: { background: "#002b36", foreground: "#93a1a1", cursor: "#93a1a1", cursorAccent: "#002b36", selectionBackground: "#073642", black: "#073642", red: "#dc322f", green: "#859900", yellow: "#b58900", blue: "#268bd2", magenta: "#d33682", cyan: "#2aa198", white: "#eee8d5", brightBlack: "#586e75", brightRed: "#cb4b16", brightGreen: "#586e75", brightYellow: "#657b83", brightBlue: "#839496", brightMagenta: "#6c71c4", brightCyan: "#93a1a1", brightWhite: "#fdf6e3" },
  },
  matrix: {
    label: ["经典黑绿", "Classic green"],
    background: "#000000",
    theme: { background: "#000000", foreground: "#33ff66", cursor: "#33ff66", cursorAccent: "#000000", selectionBackground: "#33ff6640" },
  },
};

export interface TerminalPrefs {
  fontSize: number;
  theme: string;
  copyOnSelect: boolean;
  autoReconnect: boolean;
}

const prefsKey = "server-panel-terminal-prefs-v1";
const snippetsKey = "server-panel-terminal-snippets-v1";

export function loadTerminalPrefs(): TerminalPrefs {
  const defaults: TerminalPrefs = { fontSize: 13, theme: "stone", copyOnSelect: false, autoReconnect: true };
  try {
    const stored = JSON.parse(window.localStorage.getItem(prefsKey) || "{}") as Partial<TerminalPrefs>;
    const fontSize = typeof stored.fontSize === "number" ? Math.min(28, Math.max(9, stored.fontSize)) : defaults.fontSize;
    // "midnight" was the old default rather than a choice; move it to the panel palette.
    const theme = stored.theme && stored.theme !== "midnight" && terminalThemes[stored.theme] ? stored.theme : defaults.theme;
    return { ...defaults, ...stored, fontSize, theme };
  } catch {
    return defaults;
  }
}

type Snippet = { name: string; command: string };
const defaultSnippets = (tx: Tx): Snippet[] => [
  { name: tx("系统负载", "Load"), command: "uptime" },
  { name: tx("资源占用 Top", "Top processes"), command: "top -bn1 | head -20" },
  { name: tx("磁盘空间", "Disk usage"), command: "df -h" },
  { name: tx("内存", "Memory"), command: "free -m" },
  { name: tx("监听端口", "Listening ports"), command: "ss -lntp" },
  { name: tx("失败的服务", "Failed services"), command: "systemctl --failed" },
  { name: tx("最近错误日志", "Recent errors"), command: "journalctl -p err -n 50 --no-pager" },
  { name: tx("Docker 容器", "Docker containers"), command: "docker ps -a" },
];

async function readClipboard(): Promise<string | null> {
  if (!navigator.clipboard?.readText || !window.isSecureContext) return null;
  try {
    return await navigator.clipboard.readText();
  } catch {
    return null;
  }
}

export interface SessionHandle {
  copySelection(): void;
  paste(text?: string): void;
  clear(): void;
  interrupt(): void;
  send(text: string): void;
  reconnect(): void;
  disconnect(): void;
  download(): void;
  /** The selection, or the last screenful of output when nothing is selected. */
  snapshot(): string;
  findNext(term: string): boolean;
  findPrevious(term: string): boolean;
  clearSearch(): void;
  focus(): void;
}

interface SessionProps {
  hostId: string;
  hostName: string;
  mode: string;
  ready: boolean;
  active: boolean;
  prefs: TerminalPrefs;
  autoConnect: boolean;
  onState: (state: { connected: boolean; connecting: boolean; label: string; size?: string; channel?: string }) => void;
  onNeedPaste: () => void;
  initialCommand?: string;
}

const TerminalSession = forwardRef<SessionHandle, SessionProps>(function TerminalSession({ hostId, hostName, mode, ready, active, prefs, autoConnect, onState, onNeedPaste, initialCommand }, ref) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const visible = useWorkbenchVisible();
  const focused = useWorkbenchFocused();
  const containerRef = useRef<HTMLDivElement | null>(null);
  const terminalRef = useRef<XTerm | null>(null);
  const fitRef = useRef<{ fit: () => void } | null>(null);
  const searchRef = useRef<{ findNext: (term: string, options?: object) => boolean; findPrevious: (term: string, options?: object) => boolean; clearDecorations: () => void } | null>(null);
  const socketRef = useRef<WebSocket | null>(null);
  const generationRef = useRef(0);
  const inputReadyRef = useRef(false);
  const userClosedRef = useRef(false);
  const retryRef = useRef(0);
  const retryTimer = useRef<number>();
  const connectionTimer = useRef<number>();
  const prefsRef = useRef(prefs);
  prefsRef.current = prefs;
  const activeRef = useRef(active && visible && focused);
  activeRef.current = active && visible && focused;
  const onStateRef = useRef(onState);
  onStateRef.current = onState;
  const [channel, setChannel] = useState("");
  const startedRef = useRef(false);
  const initialSentRef = useRef(false);
  const initialRef = useRef(initialCommand);

  const report = useCallback((connected: boolean, connecting: boolean, label: string) => {
    const terminal = terminalRef.current;
    onStateRef.current({ connected, connecting, label, size: terminal ? `${terminal.cols}×${terminal.rows}` : undefined, channel });
  }, [channel]);

  const sendFrame = useCallback((frame: Record<string, unknown>) => {
    if (socketRef.current?.readyState === WebSocket.OPEN) socketRef.current.send(JSON.stringify(frame));
  }, []);

  const resize = useCallback(() => {
    try {
      fitRef.current?.fit();
    } catch {
      /* hidden terminals measure as zero; the next resize retries */
    }
    const terminal = terminalRef.current;
    if (terminal) sendFrame({ type: "resize", cols: terminal.cols, rows: terminal.rows });
  }, [sendFrame]);

  const disconnect = useCallback((byUser = true) => {
    userClosedRef.current = byUser;
    window.clearTimeout(connectionTimer.current);
    window.clearTimeout(retryTimer.current);
    inputReadyRef.current = false;
    generationRef.current += 1;
    socketRef.current?.close();
    socketRef.current = null;
    report(false, false, byUser ? tx("已断开", "Disconnected") : tx("连接已中断", "Connection lost"));
  }, [report, tx]);

  const connect = useCallback(() => {
    if (!hostId || !ready) return;
    generationRef.current += 1;
    socketRef.current?.close();
    const generation = generationRef.current;
    userClosedRef.current = false;
    window.clearTimeout(retryTimer.current);
    report(false, true, tx("连接中…", "Connecting…"));
    const socket = new WebSocket(v8WebSocketURL(v8TerminalURL(hostId, mode)));
    socketRef.current = socket;
    connectionTimer.current = window.setTimeout(() => {
      if (generation !== generationRef.current || inputReadyRef.current) return;
      socket.close();
      report(false, false, tx("连接超时", "Timed out"));
    }, 90000);
    // A busy Windows host can need half a minute or more to start PowerShell.
    const slowStartTimer = window.setTimeout(() => {
      if (generation !== generationRef.current || inputReadyRef.current) return;
      report(false, true, tx("主机较慢，正在等待终端启动…", "Host is slow; waiting for the shell to start…"));
    }, 8000);
    socket.addEventListener("close", () => window.clearTimeout(slowStartTimer));
    // An idle shell sends nothing; a heartbeat keeps the socket (and any proxy
    // in front of the panel) from timing it out.
    const heartbeat = window.setInterval(() => {
      if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify({ type: "ping" }));
    }, 25000);
    socket.addEventListener("close", () => window.clearInterval(heartbeat));
    socket.onmessage = (event) => {
      if (generation !== generationRef.current) return;
      let frame: Record<string, unknown>;
      try {
        frame = object(JSON.parse(event.data));
      } catch {
        terminalRef.current?.write(String(event.data));
        return;
      }
      if (frame.type === "pong") return;
      if (frame.type === "opened") {
        window.clearTimeout(connectionTimer.current);
        inputReadyRef.current = true;
        retryRef.current = 0;
        const transport = String(frame.transport || (mode === "direct" ? "SSH" : "Agent"));
        setChannel(transport);
        resize();
        report(true, false, tx("已连接", "Connected"));
        if (activeRef.current) terminalRef.current?.focus();
        // Only the first connection types it; a reconnect gets a plain shell.
        if (initialRef.current && !initialSentRef.current) {
          initialSentRef.current = true;
          const command = initialRef.current;
          window.setTimeout(() => sendFrame({ type: "input", data: command + "\r" }), 400);
        }
        return;
      }
      if (frame.type === "closed" || frame.type === "exit") {
        inputReadyRef.current = false;
        userClosedRef.current = true;
        report(false, false, frame.type === "exit" ? tx("会话已退出", "Session exited") + (frame.exitCode !== undefined ? ` (${String(frame.exitCode)})` : "") : tx("会话已结束", "Session ended"));
        terminalRef.current?.write(`\r\n\x1b[90m[${tx("会话已结束，点击「重连」开启新会话", "session ended — click Reconnect for a new one")}]\x1b[0m\r\n`);
        socket.close();
        return;
      }
      const value = terminalOutputFromFrame(frame);
      if (value !== undefined) terminalRef.current?.write(value);
      else if (frame.type === "error") {
        window.clearTimeout(connectionTimer.current);
        inputReadyRef.current = false;
        report(false, false, tx("连接失败", "Failed"));
        toast(tx("终端连接失败", "Terminal connection failed"), String(frame.error || t("core.sessionFailed")));
        socket.close();
      }
    };
    socket.onclose = () => {
      if (generation !== generationRef.current) return;
      window.clearTimeout(connectionTimer.current);
      const wasReady = inputReadyRef.current;
      inputReadyRef.current = false;
      socketRef.current = null;
      if (!userClosedRef.current && prefsRef.current.autoReconnect && retryRef.current < 5) {
        retryRef.current += 1;
        const delay = Math.min(15000, 1500 * retryRef.current);
        report(false, true, tx("连接中断，{s} 秒后自动重连（第 {n} 次）", "Connection lost; reconnecting in {s}s (attempt {n})", { s: Math.round(delay / 1000), n: retryRef.current }));
        if (wasReady) terminalRef.current?.write(`\r\n\x1b[33m[${tx("连接中断，正在重连…", "connection lost, reconnecting…")}]\x1b[0m\r\n`);
        retryTimer.current = window.setTimeout(connect, delay);
        return;
      }
      if (!userClosedRef.current) report(false, false, tx("连接已中断", "Connection lost"));
    };
  }, [hostId, mode, ready, report, resize, sendFrame, t, toast, tx]);

  // Create the xterm instance once per session.
  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    const initial = prefsRef.current;
    const terminal = new XTerm({
      cursorBlink: true,
      convertEol: true,
      scrollback: 10000,
      allowProposedApi: true,
      fontFamily: "\"JetBrains Mono\", \"Cascadia Mono\", \"Cascadia Code\", Consolas, \"Sarasa Mono SC\", ui-monospace, SFMono-Regular, Menlo, monospace",
      fontSize: initial.fontSize,
      lineHeight: 1.2,
      theme: terminalThemes[initial.theme]?.theme,
      rightClickSelectsWord: false,
    });
    terminal.open(container);
    terminalRef.current = terminal;
    let disposed = false;
    void Promise.all([import("@xterm/addon-fit"), import("@xterm/addon-search"), import("@xterm/addon-web-links")]).then(([fitModule, searchModule, linksModule]) => {
      if (disposed) return;
      const fit = new fitModule.FitAddon();
      terminal.loadAddon(fit);
      fitRef.current = fit;
      const search = new searchModule.SearchAddon();
      terminal.loadAddon(search);
      searchRef.current = search;
      terminal.loadAddon(new linksModule.WebLinksAddon());
      try {
        fit.fit();
      } catch {
        /* measured later */
      }
    });
    terminal.attachCustomKeyEventHandler((event) => {
      if (event.type !== "keydown") return true;
      const key = event.key.toLowerCase();
      const modifier = event.ctrlKey || event.metaKey;
      // Paste: let the browser fire its native paste event, which xterm turns
      // into input. It works on plain HTTP, where the clipboard API does not
      // exist; returning false only stops xterm from sending ^V itself.
      if (modifier && key === "v") return false;
      // Copy with a selection: Ctrl+C copies (like Windows Terminal) and
      // Ctrl+C without one still interrupts. The native copy event carries
      // xterm's selection, again without the clipboard API.
      if (modifier && !event.shiftKey && key === "c" && terminal.hasSelection()) {
        window.setTimeout(() => terminal.clearSelection(), 0);
        toast(tx("已复制", "Copied"));
        return false;
      }
      if (event.ctrlKey && event.shiftKey && key === "c") {
        // Ctrl+Shift+C would open the browser's inspector; copy explicitly.
        event.preventDefault();
        const selection = terminal.getSelection();
        if (selection) void copyText(selection).then(() => toast(tx("已复制", "Copied")), () => toast(tx("复制失败，请用 Ctrl+C 或右键复制", "Copy failed; use Ctrl+C or right-click")));
        return false;
      }
      return true;
    });
    const sendInput = (data: string) => {
      if (inputReadyRef.current && socketRef.current?.readyState === WebSocket.OPEN) socketRef.current.send(JSON.stringify({ type: "input", data }));
    };
    const dataSubscription = terminal.onData((data) => {
      if (activeRef.current) sendInput(data);
    });
    const selectionSubscription = terminal.onSelectionChange(() => {
      const selection = terminal.getSelection();
      if (prefsRef.current.copyOnSelect && selection) void copyText(selection).catch(() => undefined);
    });
    const contextMenu = (event: MouseEvent) => {
      event.preventDefault();
      const selection = terminal.getSelection();
      if (selection) {
        void copyText(selection).then(() => toast(tx("已复制选中内容", "Selection copied")));
        terminal.clearSelection();
      } else {
        void readClipboard().then((text) => (text ? sendInput(text) : onNeedPaste()));
      }
    };
    container.addEventListener("contextmenu", contextMenu);
    const observer = new ResizeObserver(() => {
      window.clearTimeout(resizeTimer);
      resizeTimer = window.setTimeout(resize, 80);
    });
    let resizeTimer = 0;
    observer.observe(container);
    return () => {
      disposed = true;
      observer.disconnect();
      container.removeEventListener("contextmenu", contextMenu);
      dataSubscription.dispose();
      selectionSubscription.dispose();
      terminal.dispose();
      terminalRef.current = null;
      fitRef.current = null;
      searchRef.current = null;
    };
    // The xterm instance lives for the whole session tab.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    const terminal = terminalRef.current;
    if (!terminal) return;
    terminal.options.fontSize = prefs.fontSize;
    terminal.options.theme = terminalThemes[prefs.theme]?.theme;
    window.setTimeout(resize, 30);
  }, [prefs.fontSize, prefs.theme, resize]);

  useEffect(() => {
    if (active && visible) {
      window.setTimeout(() => {
        resize();
        if (focused) terminalRef.current?.focus();
      }, 30);
    }
  }, [active, visible, focused, resize]);

  useEffect(() => {
    if (autoConnect && ready && hostId && visible && !startedRef.current) {
      startedRef.current = true;
      connect();
    }
  }, [autoConnect, connect, hostId, ready, visible]);

  useEffect(() => () => {
    userClosedRef.current = true;
    window.clearTimeout(retryTimer.current);
    window.clearTimeout(connectionTimer.current);
    generationRef.current += 1;
    socketRef.current?.close();
  }, []);

  useImperativeHandle(ref, () => ({
    copySelection() {
      const selection = terminalRef.current?.getSelection() || "";
      if (!selection) {
        toast(tx("请先用鼠标选择要复制的文本", "Select some text first"));
        return;
      }
      void copyText(selection).then(() => toast(tx("已复制", "Copied")), () => toast(tx("复制失败", "Copy failed")));
    },
    paste(text) {
      if (text === undefined) {
        void readClipboard().then((value) => (value ? this.paste(value) : onNeedPaste()));
        return;
      }
      if (inputReadyRef.current) {
        terminalRef.current?.paste(text);
        terminalRef.current?.focus();
      }
    },
    clear() {
      terminalRef.current?.clear();
    },
    interrupt() {
      sendFrame({ type: "input", data: "\u0003" });
    },
    send(text) {
      if (!inputReadyRef.current) {
        toast(tx("终端尚未连接", "The terminal is not connected"));
        return;
      }
      sendFrame({ type: "input", data: text });
      terminalRef.current?.focus();
    },
    reconnect() {
      retryRef.current = 0;
      connect();
    },
    disconnect() {
      disconnect(true);
    },
    download() {
      const terminal = terminalRef.current;
      if (!terminal) return;
      const buffer = terminal.buffer.active;
      const lines: string[] = [];
      for (let index = 0; index < buffer.length; index += 1) lines.push(buffer.getLine(index)?.translateToString(true) ?? "");
      while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
      const url = URL.createObjectURL(new Blob([lines.join("\n") + "\n"], { type: "text/plain;charset=utf-8" }));
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = `terminal-${hostName || hostId}-${new Date().toISOString().replace(/[:.]/g, "-")}.log`;
      anchor.click();
      URL.revokeObjectURL(url);
    },
    snapshot() {
      const terminal = terminalRef.current;
      if (!terminal) return "";
      const selection = terminal.getSelection();
      if (selection.trim()) return selection;
      const buffer = terminal.buffer.active;
      const lines: string[] = [];
      for (let index = Math.max(0, buffer.length - 400); index < buffer.length; index += 1) lines.push(buffer.getLine(index)?.translateToString(true) ?? "");
      while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
      return lines.slice(-80).join("\n");
    },
    findNext(term) {
      return searchRef.current?.findNext(term, { decorations: { matchOverviewRuler: "#fbbf24", activeMatchColorOverviewRuler: "#f97316", matchBackground: "#fbbf2455", activeMatchBackground: "#f9731688" } }) ?? false;
    },
    findPrevious(term) {
      return searchRef.current?.findPrevious(term, { decorations: { matchOverviewRuler: "#fbbf24", activeMatchColorOverviewRuler: "#f97316", matchBackground: "#fbbf2455", activeMatchBackground: "#f9731688" } }) ?? false;
    },
    clearSearch() {
      searchRef.current?.clearDecorations();
    },
    focus() {
      terminalRef.current?.focus();
    },
  }), [connect, disconnect, hostId, hostName, onNeedPaste, sendFrame, toast, tx]);

  return (
    <div
      ref={containerRef}
      role="application"
      aria-label={tx("终端", "Terminal")}
      className={`${active ? "block" : "hidden"} h-full w-full overflow-hidden p-2`}
      style={{ background: terminalThemes[prefs.theme]?.background }}
      onClick={() => terminalRef.current?.focus()}
    />
  );
});

interface TabState {
  id: string;
  title: string;
  /** Typed once when the session opens, e.g. entering a container. */
  initial?: string;
  connected: boolean;
  connecting: boolean;
  label: string;
  size?: string;
  channel?: string;
}

let tabSeed = 0;

// Keys a phone keyboard lacks, as the bytes a terminal sends for them.
const touchKeys: Array<[string, string]> = [
  ["Esc", "\x1b"], ["Tab", "\t"], ["↑", "\x1b[A"], ["↓", "\x1b[B"], ["←", "\x1b[D"], ["→", "\x1b[C"],
  ["^C", "\x03"], ["^D", "\x04"], ["^Z", "\x1a"], ["^L", "\x0c"], ["^R", "\x12"],
  ["|", "|"], ["/", "/"], ["-", "-"], ["~", "~"], ["Home", "\x1b[H"], ["End", "\x1b[F"], ["PgUp", "\x1b[5~"], ["PgDn", "\x1b[6~"],
];

export function TerminalPage({
  hostId: preferredHostId,
  hostReady: requestedReady,
  hostReadyMessage: requestedMessage,
  compact = false,
}: { hostId?: string; hostReady?: boolean; hostReadyMessage?: string; compact?: boolean } = {}) {
  const { t, tx } = useI18n();
  const { toast } = useToast();
  const { selectedHostId, setSelectedHostId } = useAppStore();
  const hosts = useV8Query((signal) => v8Api.listHosts({ signal }).then((response) => requireSuccess(response, t("core.operationFailed"))), [], { passSignal: true, dedupKey: "hosts-list" });
  const hostId = preferredHostId || selectedHostId;
  const host = hosts.data?.hosts.find((item) => item.id === hostId);
  const capabilities = useV8Query(
    (signal) => (hostId ? v8Api.getHostCapabilities(hostId, { signal }).then((response) => requireSuccess(response, t("core.operationFailed"))) : Promise.resolve(undefined)),
    [hostId],
    { enabled: Boolean(hostId && hosts.data && host), passSignal: true, dedupKey: hostId ? `host-capabilities:${hostId}` : undefined, cacheTtlMs: 5000 },
  );
  const mode = String(host?.connectionMode || "agent").toLowerCase();
  const capabilityReady = Boolean(hostId && capabilities.data && !capabilities.error && (mode === "direct" || capabilities.data.agent.status === "online") && (mode === "direct" || hasCapability(capabilities.data.agent.capabilities, "terminal")));
  const ready = requestedReady ?? capabilityReady;
  const availabilityState = resolveHostAvailability({
    hostsLoaded: hosts.data !== undefined,
    hostsCount: hosts.data?.hosts.length ?? 0,
    selectedHostId: hostId,
    selectedHostExists: hostId ? Boolean(host) : undefined,
    connectionMode: mode,
    hostStatus: readHostStatus(host),
    agentStatus: capabilities.data?.agent.status,
    capabilityReady: ready,
    capabilityKnown: Boolean(capabilities.data && !capabilities.error),
  });
  const message = requestedMessage || (capabilities.loading ? t("core.loading") : capabilities.error ? hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "terminal", connectionMode: mode }) || errorMessage(capabilities.error, t) : hostAvailabilityMessage(availabilityState, t, { isAdmin: true, capability: "terminal", connectionMode: mode }));
  const [prefs, setPrefs] = useState<TerminalPrefs>(() => loadTerminalPrefs());
  const [tabs, setTabs] = useState<TabState[]>(() => [{ id: `tab-${(tabSeed += 1)}`, title: "1", connected: false, connecting: false, label: "" }]);
  const [activeTab, setActiveTab] = useState(tabs[0].id);
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchTerm, setSearchTerm] = useState("");
  const [snippetsOpen, setSnippetsOpen] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [pasteOpen, setPasteOpen] = useState(false);
  const [pasteText, setPasteText] = useState("");
  const [snippets, setSnippets] = useState<Snippet[]>(() => {
    try {
      const stored = JSON.parse(window.localStorage.getItem(snippetsKey) || "null") as Snippet[] | null;
      return Array.isArray(stored) ? stored : defaultSnippets(tx);
    } catch {
      return defaultSnippets(tx);
    }
  });
  const [snippetDraft, setSnippetDraft] = useState({ name: "", command: "" });
  const handles = useRef(new Map<string, SessionHandle | null>());
  const frameRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    try {
      window.localStorage.setItem(prefsKey, JSON.stringify(prefs));
    } catch {
      /* preferences are optional */
    }
  }, [prefs]);
  useEffect(() => {
    try {
      window.localStorage.setItem(snippetsKey, JSON.stringify(snippets));
    } catch {
      /* snippets are optional */
    }
  }, [snippets]);
  // A different host starts from a single fresh session.
  const previousHost = useRef(hostId);
  useEffect(() => {
    if (previousHost.current === hostId) return;
    previousHost.current = hostId;
    const id = `tab-${(tabSeed += 1)}`;
    setTabs([{ id, title: "1", connected: false, connecting: false, label: "" }]);
    setActiveTab(id);
  }, [hostId]);

  // Other pages (e.g. Docker "enter container") ask for a tab running a
  // command: through sessionStorage when this page mounts, or an event when
  // it is already open.
  useEffect(() => {
    const take = () => {
      const request = peekTerminalRun();
      if (!request) return;
      // A different host first switches the page; this effect runs again
      // for the new host and takes the request then.
      if (request.hostId !== hostId) { setSelectedHostId(request.hostId, { syncUrl: false }); return; }
      takeTerminalRun();
      const id = `tab-${(tabSeed += 1)}`;
      const title = (request.title || "cmd").slice(0, 24);
      const command = request.command;
      setTabs((items) => {
        // Reuse an unconnected first tab instead of leaving it idle.
        const rest = items.length === 1 && !items[0].connected && !items[0].connecting ? [] : items.slice(-7);
        return [...rest, { id, title, connected: false, connecting: false, label: "", initial: command }];
      });
      setActiveTab(id);
    };
    take();
    window.addEventListener(terminalRunEvent, take);
    return () => window.removeEventListener(terminalRunEvent, take);
  }, [hostId, setSelectedHostId]);

  const current = handles.current.get(activeTab) || null;
  const activeState = tabs.find((tab) => tab.id === activeTab);
  const updateTab = useCallback((id: string, state: Partial<TabState>) => setTabs((items) => items.map((tab) => (tab.id === id ? { ...tab, ...state } : tab))), []);
  function addTab() {
    if (tabs.length >= 8) {
      toast(tx("最多同时打开 8 个终端", "At most 8 terminals can be open"));
      return;
    }
    const id = `tab-${(tabSeed += 1)}`;
    const used = new Set(tabs.map((tab) => tab.title));
    let index = 1;
    while (used.has(String(index))) index += 1;
    setTabs((items) => [...items, { id, title: String(index), connected: false, connecting: false, label: "" }]);
    setActiveTab(id);
  }
  function closeTab(id: string) {
    handles.current.get(id)?.disconnect();
    handles.current.delete(id);
    setTabs((items) => {
      const next = items.filter((tab) => tab.id !== id);
      if (!next.length) {
        const fresh = { id: `tab-${(tabSeed += 1)}`, title: "1", connected: false, connecting: false, label: "" };
        setActiveTab(fresh.id);
        return [fresh];
      }
      if (id === activeTab) setActiveTab(next[next.length - 1].id);
      return next;
    });
  }
  const setFont = (delta: number) => setPrefs((value) => ({ ...value, fontSize: Math.min(28, Math.max(9, value.fontSize + delta)) }));
  function toggleFullscreen() {
    const element = frameRef.current;
    if (!element) return;
    if (document.fullscreenElement) void document.exitFullscreen();
    else void element.requestFullscreen?.();
  }
  function runSearch(forward: boolean) {
    if (!searchTerm || !current) return;
    const found = forward ? current.findNext(searchTerm) : current.findPrevious(searchTerm);
    if (!found) toast(tx("没有找到", "No match"), searchTerm);
  }
  function sendPaste() {
    if (!pasteText) return;
    current?.paste(pasteText);
    setPasteText("");
    setPasteOpen(false);
  }
  function addSnippet() {
    if (!snippetDraft.command.trim()) return;
    setSnippets((items) => [...items, { name: snippetDraft.name.trim() || snippetDraft.command.trim().slice(0, 24), command: snippetDraft.command.trim() }]);
    setSnippetDraft({ name: "", command: "" });
  }
  const connected = Boolean(activeState?.connected);
  const iconButton = "h-8 w-8";

  return (
    <div className={compact ? "flex h-full min-h-[420px] flex-col gap-2" : "space-y-4"}>
      {!compact && (
        <div className="flex flex-col justify-between gap-3 md:flex-row md:items-end">
          <div>
            <p className="text-2xl font-semibold tracking-tight">{t("nav.terminal.label")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{tx("多标签交互式终端：复制粘贴、字号与主题、搜索、快捷命令、导出日志、断线自动重连。", "Tabbed interactive terminal with copy/paste, font size and themes, search, snippets, log export and auto-reconnect.")}</p>
          </div>
          {!preferredHostId && (
            <select aria-label={t("common.selectHost")} value={hostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm">
              <option value="">{t("common.selectHost")}</option>
              {hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}
            </select>
          )}
        </div>
      )}
      {!ready && <HostAvailabilityNotice state={availabilityState} message={message} />}
      <div ref={frameRef} className={`flex min-h-0 flex-col overflow-hidden rounded-xl border bg-card shadow-sm ${compact ? "flex-1" : ""}`}>
        <div className="flex flex-wrap items-center gap-1 border-b bg-muted/40 px-2 py-1.5">
          <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
            {tabs.map((tab) => (
              <div key={tab.id} className={`group flex shrink-0 items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${tab.id === activeTab ? "border-primary/40 bg-background shadow-sm" : "border-transparent text-muted-foreground hover:bg-background/60"}`}>
                <button type="button" className="flex items-center gap-1.5" onClick={() => setActiveTab(tab.id)}>
                  {tab.connecting ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className={`h-1.5 w-1.5 rounded-full ${tab.connected ? "bg-emerald-500" : "bg-slate-400"}`} />}
                  <TerminalSquare className="h-3.5 w-3.5" />
                  <span>{host?.name || tx("终端", "Terminal")} #{tab.title}</span>
                </button>
                <button type="button" aria-label={tx("关闭标签", "Close tab")} className="rounded p-0.5 opacity-60 hover:bg-muted hover:opacity-100" onClick={() => closeTab(tab.id)}><X className="h-3 w-3" /></button>
              </div>
            ))}
            <Button size="icon" variant="ghost" className="h-7 w-7 shrink-0" onClick={addTab} disabled={!ready} title={tx("新建终端标签", "New terminal tab")} aria-label={tx("新建终端标签", "New terminal tab")}><Plus className="h-3.5 w-3.5" /></Button>
          </div>
          <div className="flex flex-wrap items-center gap-0.5">
            {connected ? (
              <Button size="sm" variant="ghost" className="h-8" onClick={() => current?.disconnect()}><XCircle className="h-3.5 w-3.5" />{t("core.disconnect")}</Button>
            ) : (
              <Button size="sm" className="h-8" onClick={() => current?.reconnect()} disabled={!ready || activeState?.connecting}>{activeState?.connecting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Wifi className="h-3.5 w-3.5" />}{activeState?.label ? tx("重连", "Reconnect") : t("core.connect")}</Button>
            )}
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.copySelection()} title={tx("复制选中（Ctrl+Shift+C）", "Copy selection (Ctrl+Shift+C)")} aria-label={tx("复制", "Copy")}><ClipboardCopy className="h-4 w-4" /></Button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.paste()} disabled={!connected} title={tx("粘贴（Ctrl+V / Ctrl+Shift+V / 右键）", "Paste (Ctrl+V / Ctrl+Shift+V / right-click)")} aria-label={tx("粘贴", "Paste")}><ClipboardPaste className="h-4 w-4" /></Button>
            <Button size="icon" variant={searchOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setSearchOpen((value) => !value)} title={tx("搜索输出", "Search output")} aria-label={tx("搜索", "Search")}><Search className="h-4 w-4" /></Button>
            <Button size="icon" variant={snippetsOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setSnippetsOpen((value) => !value)} title={tx("快捷命令", "Snippets")} aria-label={tx("快捷命令", "Snippets")}><Zap className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => setFont(-1)} title={tx("缩小字号", "Smaller font")} aria-label={tx("缩小字号", "Smaller font")}><Minus className="h-4 w-4" /></Button>
            <button type="button" className="min-w-8 rounded px-1 text-center text-xs tabular-nums text-muted-foreground hover:bg-muted" onClick={() => setPrefs((value) => ({ ...value, fontSize: 13 }))} title={tx("恢复默认字号", "Reset font size")}>{prefs.fontSize}px</button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => setFont(1)} title={tx("放大字号", "Larger font")} aria-label={tx("放大字号", "Larger font")}><Plus className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.clear()} title={tx("清屏", "Clear")} aria-label={tx("清屏", "Clear")}><Eraser className="h-4 w-4" /></Button>
            <Button size="sm" variant="ghost" className="h-8 px-2 text-xs font-mono" onClick={() => current?.interrupt()} disabled={!connected} title={tx("发送中断信号", "Send interrupt")}>^C</Button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => { const text = current?.snapshot() || ""; if (text.trim()) askAI({ prompt: askPrompts.terminal(text), hostId: hostId || undefined }); else toast(tx("终端里还没有输出", "No terminal output yet")); }} title={tx("问 AI：解释选中内容或最近的输出", "Ask AI about the selection or recent output")} aria-label={tx("问 AI", "Ask AI")}><Sparkles className="h-4 w-4" /></Button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.download()} title={tx("导出会话日志", "Export session log")} aria-label={tx("导出日志", "Export log")}><Download className="h-4 w-4" /></Button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={toggleFullscreen} title={t("core.fullscreen")} aria-label={t("core.fullscreen")}><Maximize2 className="h-4 w-4" /></Button>
            <Button size="icon" variant={settingsOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setSettingsOpen((value) => !value)} title={tx("终端设置", "Terminal settings")} aria-label={tx("终端设置", "Terminal settings")}><Settings2 className="h-4 w-4" /></Button>
          </div>
        </div>
        {searchOpen && (
          <div className="flex items-center gap-2 border-b px-3 py-1.5">
            <Search className="h-3.5 w-3.5 text-muted-foreground" />
            <input autoFocus value={searchTerm} onChange={(event) => setSearchTerm(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") runSearch(!event.shiftKey); if (event.key === "Escape") { setSearchOpen(false); current?.clearSearch(); } }} placeholder={tx("在输出中搜索（Enter 下一个，Shift+Enter 上一个）", "Search output (Enter next, Shift+Enter previous)")} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-xs" />
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => runSearch(false)} aria-label={tx("上一个", "Previous")}><ArrowUp className="h-3.5 w-3.5" /></Button>
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => runSearch(true)} aria-label={tx("下一个", "Next")}><ArrowDown className="h-3.5 w-3.5" /></Button>
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => { setSearchOpen(false); current?.clearSearch(); }} aria-label={tx("关闭搜索", "Close search")}><X className="h-3.5 w-3.5" /></Button>
          </div>
        )}
        {settingsOpen && (
          <div className="grid gap-3 border-b px-3 py-2.5 text-xs sm:grid-cols-4">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("配色主题", "Theme")}</span><select value={prefs.theme} onChange={(event) => setPrefs((value) => ({ ...value, theme: event.target.value }))} className="h-8 w-full rounded-md border bg-background px-2">{Object.entries(terminalThemes).map(([key, value]) => <option key={key} value={key}>{tx(value.label[0], value.label[1])}</option>)}</select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("字号", "Font size")}</span><input type="range" min={9} max={28} value={prefs.fontSize} onChange={(event) => setPrefs((value) => ({ ...value, fontSize: Number(event.target.value) }))} className="w-full" /></label>
            <label className="flex items-center gap-2 pt-4"><input type="checkbox" checked={prefs.copyOnSelect} onChange={(event) => setPrefs((value) => ({ ...value, copyOnSelect: event.target.checked }))} />{tx("选中即复制", "Copy on select")}</label>
            <label className="flex items-center gap-2 pt-4"><input type="checkbox" checked={prefs.autoReconnect} onChange={(event) => setPrefs((value) => ({ ...value, autoReconnect: event.target.checked }))} />{tx("断线自动重连", "Auto-reconnect")}</label>
            <p className="text-[11px] text-muted-foreground sm:col-span-4">{tx("快捷键：选中文字后 Ctrl+C（或 Ctrl+Shift+C）复制，没有选中时 Ctrl+C 仍是中断；Ctrl+V 粘贴；右键有选中则复制。通过 HTTP 访问时右键无法读取剪贴板，会弹出粘贴框，直接用 Ctrl+V 即可。", "Shortcuts: with a selection Ctrl+C (or Ctrl+Shift+C) copies, without one Ctrl+C still interrupts; Ctrl+V pastes; right-click copies a selection. Over plain HTTP right-click cannot read the clipboard and opens a paste box; just use Ctrl+V.")}</p>
          </div>
        )}
        {pasteOpen && (
          <div className="space-y-2 border-b px-3 py-2.5 text-xs">
            <p className="text-muted-foreground">{tx("浏览器不允许直接读取剪贴板，请把内容粘贴到下面（Ctrl+V），再点「发送」。", "The browser does not allow reading the clipboard here; paste below (Ctrl+V) and click Send.")}</p>
            <textarea autoFocus value={pasteText} onChange={(event) => setPasteText(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) sendPaste(); }} rows={3} className="w-full rounded-md border bg-background p-2 font-mono" />
            <div className="flex gap-2"><Button size="sm" onClick={sendPaste} disabled={!pasteText}>{tx("发送到终端", "Send")}</Button><Button size="sm" variant="outline" onClick={() => setPasteOpen(false)}>{t("common.cancel")}</Button></div>
          </div>
        )}
        <div className="flex min-h-0 flex-1">
          <div className={`relative min-w-0 flex-1 ${compact ? "min-h-[320px]" : "h-[min(64vh,680px)] min-h-72"}`}>
            {hostId ? tabs.map((tab) => (
              <TerminalSession
                key={`${hostId}:${tab.id}`}
                ref={(handle) => { handles.current.set(tab.id, handle); }}
                hostId={hostId}
                hostName={host?.name || host?.address || hostId}
                mode={mode}
                ready={ready}
                active={tab.id === activeTab}
                prefs={prefs}
                autoConnect
                onState={(state) => updateTab(tab.id, state)}
                onNeedPaste={() => setPasteOpen(true)}
                initialCommand={tab.initial}
              />
            )) : <div className="grid h-full place-items-center text-sm text-muted-foreground">{t("core.chooseHost")}</div>}
          </div>
          {snippetsOpen && (
            <aside className="flex w-60 shrink-0 flex-col border-l bg-muted/20">
              <p className="border-b px-3 py-2 text-xs font-medium">{tx("快捷命令", "Snippets")}<span className="ml-1 font-normal text-muted-foreground">{tx("（点击插入，Shift+点击直接执行）", "(click inserts, Shift+click runs)")}</span></p>
              <div className="min-h-0 flex-1 space-y-1 overflow-y-auto p-2">
                {snippets.map((item, index) => (
                  <div key={`${item.name}-${index}`} className="group flex items-start gap-1 rounded-md px-2 py-1.5 hover:bg-background">
                    <button type="button" className="min-w-0 flex-1 text-left" onClick={(event) => current?.send(item.command + (event.shiftKey ? "\r" : ""))} disabled={!connected}>
                      <span className="block truncate text-xs font-medium">{item.name}</span>
                      <code className="block truncate text-[11px] text-muted-foreground">{item.command}</code>
                    </button>
                    <button type="button" className="rounded p-0.5 text-destructive opacity-0 group-hover:opacity-100" aria-label={tx("删除", "Delete")} onClick={() => setSnippets((items) => items.filter((_, position) => position !== index))}><Trash2 className="h-3 w-3" /></button>
                  </div>
                ))}
              </div>
              <div className="space-y-1.5 border-t p-2">
                <input value={snippetDraft.name} onChange={(event) => setSnippetDraft((value) => ({ ...value, name: event.target.value }))} placeholder={tx("名称", "Name")} className="h-7 w-full rounded border bg-background px-2 text-xs" />
                <input value={snippetDraft.command} onChange={(event) => setSnippetDraft((value) => ({ ...value, command: event.target.value }))} onKeyDown={(event) => { if (event.key === "Enter") addSnippet(); }} placeholder={tx("命令", "Command")} className="h-7 w-full rounded border bg-background px-2 font-mono text-xs" />
                <div className="flex gap-1"><Button size="sm" className="h-7 flex-1 text-xs" onClick={addSnippet} disabled={!snippetDraft.command.trim()}><Plus className="h-3 w-3" />{tx("添加", "Add")}</Button><Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => setSnippets(defaultSnippets(tx))} title={tx("恢复默认", "Reset")}><RefreshCw className="h-3 w-3" /></Button></div>
              </div>
            </aside>
          )}
        </div>
        {/* Phones have no Esc, Tab, Ctrl or arrow keys: tap them here. The
            buttons never take focus, so the soft keyboard stays open. */}
        <div className="no-scrollbar flex gap-1 overflow-x-auto border-t bg-muted/40 px-2 py-1.5 md:hidden" aria-label={tx("快捷按键", "Special keys")}>
          {touchKeys.map(([label, sequence]) => <button key={label} type="button" disabled={!connected} onPointerDown={(event) => event.preventDefault()} onClick={() => current?.send(sequence)} className="h-9 min-w-[2.75rem] shrink-0 rounded-lg border bg-card px-2 font-mono text-xs active:bg-primary active:text-primary-foreground disabled:opacity-40">{label}</button>)}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t bg-muted/30 px-3 py-1 text-[11px] text-muted-foreground">
          <Badge data-testid="terminal-connection-status" variant={connected ? "success" : "secondary"}>{activeState?.label || tx("未连接", "Not connected")}</Badge>
          <span>{host?.name || host?.address || "—"}</span>
          <span>{mode === "direct" ? "SSH" : "Agent"}{activeState?.channel ? ` · ${activeState.channel}` : ""}</span>
          {activeState?.size && <span className="tabular-nums">{activeState.size}</span>}
          <span className="ml-auto hidden sm:inline">{tx("选中后 Ctrl+C 复制", "select + Ctrl+C copy")} · Ctrl+V {tx("粘贴", "paste")} · {tx("右键 复制/粘贴", "right-click copy/paste")}</span>
        </div>
      </div>
    </div>
  );
}
