import { PageBarActions } from "@/components/page-bar-actions";
import { CONNECTION_BACK_EVENT } from "@/lib/network";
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
  Copy,
  Film,
  Layers,
  Columns2,
  Radio,
  ShieldAlert,
  FolderOpen,
} from "lucide-react";
import { BatchExecDialog, RecordingsDialog } from "@/pages/terminal-extras";
import { SnippetSidebar } from "@/pages/terminal-snippets";
import { isDesktop } from "@/lib/desktop";
import { findPaths, queueFiles } from "@/lib/pending-files";
import { formatBytes } from "@/lib/formatters";
import { fetchLocalShells, isLocalShell, localShellName, LOCAL_SHELL_PREFIX, type LocalShell } from "@/lib/local-shell";
import { TERMINAL_HANDOFF_EVENT, TERMINAL_HANDOFF_CANCEL_EVENT, handoffKey, newRelayId, saveLiveSessions, storeHandoff, takeHandoff, takeLiveSessions, type HandoffRequest } from "@/lib/terminal-handoff";

import { v8Api, v8TerminalURL } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { terminalOutputFromFrame } from "@/api/terminal";
import { Terminal as XTerm } from "@xterm/xterm";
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
import { useWorkbenchPath, useWorkbenchVisible, useWorkbenchFocused } from "@/layouts/workbench-context";
import { v8WebSocketURL } from "@/lib/network";
import { copyText } from "@/lib/clipboard";
import { peekTerminalRun, takeTerminalRun, terminalRunEvent } from "@/lib/terminal-run";
import { loadTerminalPrefs, terminalFonts, terminalPrefsEvent, terminalThemes, type TerminalPrefs } from "@/lib/terminal-prefs";
import { resolveRemotePath, riskInText, riskOf, submitsLine, szFiles, zmodemStart, ZMODEM_CANCEL, type Risk } from "@/lib/terminal-guard";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
export { copyText };

/** The command line under the cursor as shown on screen, wrapped rows joined. */
function screenLine(terminal: XTerm) {
  const buffer = terminal.buffer.active;
  let row = buffer.baseY + buffer.cursorY;
  while (row > 0 && buffer.getLine(row)?.isWrapped) row -= 1;
  let text = buffer.getLine(row)?.translateToString(true) ?? "";
  for (let next = row + 1; buffer.getLine(next)?.isWrapped; next += 1) text += buffer.getLine(next)?.translateToString(true) ?? "";
  return text;
}

/** A tmux session name for a tab: the same tab number comes back to the same session. */
export function tmuxSession(title: string) {
  return `sp-${title.replace(/[^A-Za-z0-9_-]/g, "") || "1"}`;
}

export type RiskPrompt = { line: string; risk: Risk };
export type ZmodemRequest = { kind: "upload" | "download"; line: string; cwd: string };

type Tx = (zh: string, en: string, values?: Record<string, string | number>) => string;

function object(value: unknown): Record<string, unknown> {
  return value && typeof value === "object" && !Array.isArray(value) ? (value as Record<string, unknown>) : {};
}
function requireSuccess<T extends { success?: boolean }>(response: T, message: string) {
  if (response.success !== true) throw new Error(message);
  return response;
}

export { terminalThemes, loadTerminalPrefs, type TerminalPrefs } from "@/lib/terminal-prefs";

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
  /** Input from another terminal (broadcast): sent as is, without checks or focus. */
  input(data: string): void;
  connected(): boolean;
  reconnect(): void;
  disconnect(): void;
  download(): void;
  /** The selection, or the last screenful of output when nothing is selected. */
  snapshot(): string;
  /** The last screens of output as plain text, kept for after a restart. */
  scrollback(): string;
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
  onState: (state: { connected?: boolean; connecting?: boolean; label?: string; size?: string; channel?: string; relay?: string }) => void;
  onNeedPaste: () => void;
  initialCommand?: string;
  relay?: string;
  keepShells: { current: boolean };
  /** Output from before the client restarted, shown dimmed above the new shell. */
  restored?: string;
  /** Laid out on screen (the active tab, or either side of a split). */
  shown?: boolean;
  /** Outlined as the pane typing goes to, in a split. */
  highlight?: boolean;
  /** tmux session to attach on every connect, for web shells on Linux. */
  persistSession?: string;
  /** Asks the user about a high-risk command; resolves true to send it. */
  onRisk?: (prompt: RiskPrompt) => Promise<boolean>;
  /** Input this terminal sent, for broadcasting to the others. */
  onInput?: (data: string) => void;
  /** The host started rz or sz; the transfer was cancelled. */
  onZmodem?: (request: ZmodemRequest) => void;
  /** Files dropped on the terminal, with the directory the shell reported. */
  onDropFiles?: (files: File[], cwd: string) => void;
  /** An absolute path Ctrl+clicked in the output. */
  onOpenPath?: (path: string) => void;
  onPointer?: () => void;
}

const TerminalSession = forwardRef<SessionHandle, SessionProps>(function TerminalSession({ hostId, hostName, mode, ready, active, prefs, autoConnect, onState, onNeedPaste, initialCommand, relay, keepShells, restored, shown, highlight, persistSession, onRisk, onInput, onZmodem, onDropFiles, onOpenPath, onPointer }, ref) {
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
  // In the client the shell lives in its gateway under this name, not in the socket.
  const relayRef = useRef(relay);
  const persistRef = useRef(persistSession);
  persistRef.current = persistSession;
  const onRiskRef = useRef(onRisk);
  onRiskRef.current = onRisk;
  const onInputRef = useRef(onInput);
  onInputRef.current = onInput;
  const onZmodemRef = useRef(onZmodem);
  onZmodemRef.current = onZmodem;
  const onDropFilesRef = useRef(onDropFiles);
  onDropFilesRef.current = onDropFiles;
  const onOpenPathRef = useRef(onOpenPath);
  onOpenPathRef.current = onOpenPath;
  const hostIdRef = useRef(hostId);
  hostIdRef.current = hostId;
  // Right-click on a selection: copy it, ask AI about it, or open a path in it.
  const [menu, setMenu] = useState<{ x: number; y: number; text: string } | null>(null);
  // The last line Enter sent, and the directory the shell reported (OSC 7).
  const lastLineRef = useRef("");
  const cwdRef = useRef("");
  const zmodemAtRef = useRef(0);
  const checkingRef = useRef(false);

  const report = useCallback((connected: boolean, connecting: boolean, label: string) => {
    const terminal = terminalRef.current;
    onStateRef.current({ connected, connecting, label, size: terminal ? `${terminal.cols}×${terminal.rows}` : undefined, channel });
  }, [channel]);

  const sendFrame = useCallback((frame: Record<string, unknown>) => {
    if (socketRef.current?.readyState === WebSocket.OPEN) socketRef.current.send(JSON.stringify(frame));
  }, []);

  // Everything typed, pasted or sent from a snippet goes through here: a
  // line that would run a high-risk command waits for the user's answer,
  // and what is sent is offered to the other terminals when broadcasting.
  const deliver = (data: string) => {
    if (!inputReadyRef.current) return;
    sendFrame({ type: "input", data });
    onInputRef.current?.(data);
  };
  const guardedSend = (data: string) => {
    const terminal = terminalRef.current;
    if (!terminal || !inputReadyRef.current) return;
    if (submitsLine(data)) {
      const enter = data === "\r";
      const text = data.replace(/\x1b\[20[01]~/g, "");
      const line = enter ? screenLine(terminal) : text.split(/\r\n|\r|\n/).filter((item) => item.trim()).pop() || "";
      lastLineRef.current = line;
      if (prefsRef.current.confirmRisky && onRiskRef.current) {
        const risk = enter ? riskOf(line) : null;
        const found = enter ? (risk ? { line: line.trim(), risk } : null) : riskInText(text);
        if (found) {
          if (checkingRef.current) return;
          checkingRef.current = true;
          void onRiskRef.current(found).then((ok) => {
            checkingRef.current = false;
            if (ok) deliver(data);
            terminalRef.current?.focus();
          });
          return;
        }
      }
    }
    deliver(data);
  };
  const guardedSendRef = useRef(guardedSend);
  guardedSendRef.current = guardedSend;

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
    sendFrame({ type: "relay-close" });
    socketRef.current?.close();
    socketRef.current = null;
    report(false, false, byUser ? tx("已断开", "Disconnected") : tx("连接已中断", "Connection lost"));
  }, [report, sendFrame, tx]);

  const connect = useCallback(() => {
    if (!hostId || !ready) return;
    generationRef.current += 1;
    // Asked for while connected, this is a new shell rather than the same one.
    if (relayRef.current && socketRef.current?.readyState === WebSocket.OPEN) {
      sendFrame({ type: "relay-close" });
      relayRef.current = newRelayId();
      onStateRef.current({ relay: relayRef.current });
    }
    socketRef.current?.close();
    const generation = generationRef.current;
    userClosedRef.current = false;
    window.clearTimeout(retryTimer.current);
    report(false, true, tx("连接中…", "Connecting…"));
    const socket = new WebSocket(v8WebSocketURL(v8TerminalURL(hostId, mode) + (relayRef.current ? `&relay=${relayRef.current}` : "")));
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
      if (frame.type === "relay-replay") {
        terminalRef.current?.reset();
        return;
      }
      // Another page has this shell now; coming back for it would throw that page out.
      if (frame.type === "relay-moved") {
        inputReadyRef.current = false;
        userClosedRef.current = true;
        report(false, false, tx("已在其他窗口打开", "Open in another window"));
        return;
      }
      if (frame.type === "opened") {
        window.clearTimeout(connectionTimer.current);
        inputReadyRef.current = true;
        retryRef.current = 0;
        const transport = String(frame.transport || (mode === "direct" ? "SSH" : "Agent"));
        setChannel(transport);
        resize();
        report(true, false, tx("已连接", "Connected"));
        if (activeRef.current) terminalRef.current?.focus();
        // A web shell is new on every connect: attach it to the tab's tmux
        // session so it comes back to where it was. (The client keeps its
        // shells itself; command tabs such as containers stay plain.)
        const persist = persistRef.current;
        if (persist && !relayRef.current && !initialRef.current) {
          sendFrame({ type: "input", data: ` if [ -z "$TMUX" ] && command -v tmux >/dev/null 2>&1; then exec tmux new-session -A -s ${persist}; fi\r` });
        }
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
      if (value !== undefined) {
        terminalRef.current?.write(value);
        // rz/sz speak Zmodem, which this terminal does not: stop them and
        // hand the transfer to the panel's own upload and download.
        const kind = typeof value === "string" ? zmodemStart(value) : null;
        if (kind && Date.now() - zmodemAtRef.current > 3000) {
          zmodemAtRef.current = Date.now();
          sendFrame({ type: "input", data: ZMODEM_CANCEL });
          onZmodemRef.current?.({ kind, line: lastLineRef.current, cwd: cwdRef.current });
        }
      } else if (frame.type === "error") {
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
      if (!userClosedRef.current && prefsRef.current.autoReconnect) {
        retryRef.current += 1;
        // Quickly at first, then every half minute for as long as the page is open.
        const delay = retryRef.current <= 5 ? Math.min(15000, 1500 * retryRef.current) : 30000;
        report(false, true, retryRef.current <= 5
          ? tx("连接中断，{s} 秒后自动重连（第 {n} 次）", "Connection lost; reconnecting in {s}s (attempt {n})", { s: Math.round(delay / 1000), n: retryRef.current })
          : tx("连接中断，每 30 秒重试一次", "Connection lost; trying again every 30s"));
        if (wasReady) terminalRef.current?.write(`\r\n\x1b[33m[${tx("连接中断，正在重连…", "connection lost, reconnecting…")}]\x1b[0m\r\n`);
        retryTimer.current = window.setTimeout(connect, delay);
        return;
      }
      if (!userClosedRef.current) report(false, false, tx("连接已中断", "Connection lost"));
    };
  }, [hostId, mode, ready, report, resize, sendFrame, t, toast, tx]);

  // Retries give up after a while; a connection that came back starts them over.
  useEffect(() => {
    const retryNow = () => {
      if (socketRef.current || userClosedRef.current || !prefsRef.current.autoReconnect) return;
      window.clearTimeout(retryTimer.current);
      retryRef.current = 0;
      connect();
    };
    window.addEventListener(CONNECTION_BACK_EVENT, retryNow);
    window.addEventListener("online", retryNow);
    return () => {
      window.removeEventListener(CONNECTION_BACK_EVENT, retryNow);
      window.removeEventListener("online", retryNow);
    };
  }, [connect]);

  // Create the xterm instance once per session.
  useEffect(() => {
    const container = containerRef.current;
    if (!container) return;
    const initial = prefsRef.current;
    const terminal = new XTerm({
      cursorBlink: initial.cursorBlink,
      cursorStyle: initial.cursorStyle,
      convertEol: true,
      scrollback: initial.scrollback,
      allowProposedApi: true,
      fontFamily: terminalFonts[initial.font]?.family || terminalFonts.default.family,
      fontSize: initial.fontSize,
      lineHeight: initial.lineHeight,
      theme: terminalThemes[initial.theme]?.theme,
      rightClickSelectsWord: false,
    });
    terminal.open(container);
    terminalRef.current = terminal;
    if (restored) {
      const lines = restored.split("\n").map((line) => `\x1b[2m${line}\x1b[0m`).join("\r\n");
      terminal.write(`${lines}\r\n\x1b[90m──── ${tx("客户端重启，已重新连接", "the client restarted; connected again")} ────\x1b[0m\r\n`);
    }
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
    const dataSubscription = terminal.onData((data) => {
      if (activeRef.current) guardedSendRef.current(data);
    });
    // Shells that report their directory (OSC 7, file://host/path) let rz
    // uploads land in the right place.
    const cwdHandler = terminal.parser.registerOscHandler(7, (value) => {
      try {
        cwdRef.current = decodeURIComponent(new URL(value).pathname);
      } catch {
        /* not a file URL */
      }
      return true;
    });
    const selectionSubscription = terminal.onSelectionChange(() => {
      const selection = terminal.getSelection();
      if (prefsRef.current.copyOnSelect && selection) void copyText(selection).catch(() => undefined);
    });
    const contextMenu = (event: MouseEvent) => {
      event.preventDefault();
      const selection = terminal.getSelection();
      if (selection) {
        setMenu({ x: event.clientX, y: event.clientY, text: selection });
      } else {
        void readClipboard().then((text) => (text ? guardedSendRef.current(text) : onNeedPaste()));
      }
    };
    container.addEventListener("contextmenu", contextMenu);
    // Files dragged in from the desktop upload into the shell's directory.
    const dragOver = (event: DragEvent) => {
      if (!onDropFilesRef.current || !event.dataTransfer?.types.includes("Files")) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "copy";
    };
    const drop = (event: DragEvent) => {
      const files = Array.from(event.dataTransfer?.files || []);
      if (!files.length || !onDropFilesRef.current) return;
      event.preventDefault();
      event.stopPropagation();
      const items = Array.from(event.dataTransfer?.items || []);
      if (items.some((item) => item.webkitGetAsEntry?.()?.isDirectory)) {
        toast(tx("暂不支持拖入文件夹", "Folders cannot be dropped"), tx("请先压缩，或逐个拖入文件", "Compress it first, or drop its files"));
        return;
      }
      onDropFilesRef.current(files, cwdRef.current);
    };
    container.addEventListener("dragover", dragOver);
    container.addEventListener("drop", drop);
    // Ctrl+click an absolute path in the output to open it in the file manager.
    const pathLinks = terminal.registerLinkProvider({
      provideLinks(row, callback) {
        const line = onOpenPathRef.current ? terminal.buffer.active.getLine(row - 1) : undefined;
        if (!line) {
          callback(undefined);
          return;
        }
        // Wide characters take two cells: map each character to its cell.
        let text = "";
        const cells: number[] = [];
        for (let x = 0; x < line.length; x += 1) {
          const cell = line.getCell(x);
          if (!cell || cell.getWidth() === 0) continue;
          const chars = cell.getChars() || " ";
          for (let index = 0; index < chars.length; index += 1) cells.push(x);
          text += chars;
        }
        const links = findPaths(text).map(({ start, path }) => ({
          range: { start: { x: cells[start] + 1, y: row }, end: { x: cells[start + path.length - 1] + 1, y: row } },
          text: path,
          activate: (event: MouseEvent, value: string) => {
            if (event.ctrlKey || event.metaKey) onOpenPathRef.current?.(value);
          },
          hover: () => { container.title = tx("Ctrl+单击在文件管理中打开", "Ctrl+click to open in the file manager"); },
          leave: () => { container.title = ""; },
        }));
        callback(links.length ? links : undefined);
      },
    });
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
      container.removeEventListener("dragover", dragOver);
      container.removeEventListener("drop", drop);
      pathLinks.dispose();
      dataSubscription.dispose();
      cwdHandler.dispose();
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
    terminal.options.cursorStyle = prefs.cursorStyle;
    terminal.options.cursorBlink = prefs.cursorBlink;
    terminal.options.scrollback = prefs.scrollback;
    terminal.options.lineHeight = prefs.lineHeight;
    terminal.options.fontFamily = terminalFonts[prefs.font]?.family || terminalFonts.default.family;
    window.setTimeout(resize, 30);
  }, [prefs.fontSize, prefs.theme, prefs.cursorStyle, prefs.cursorBlink, prefs.scrollback, prefs.lineHeight, prefs.font, resize]);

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
    if (!keepShells.current && socketRef.current?.readyState === WebSocket.OPEN) socketRef.current.send(JSON.stringify({ type: "relay-close" }));
    socketRef.current?.close();
    // Its props never change what this cleanup needs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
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
      guardedSendRef.current(text);
      terminalRef.current?.focus();
    },
    input(data) {
      if (inputReadyRef.current) sendFrame({ type: "input", data });
    },
    connected() {
      return inputReadyRef.current;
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
    scrollback() {
      const terminal = terminalRef.current;
      if (!terminal) return "";
      const buffer = terminal.buffer.active;
      const lines: string[] = [];
      for (let index = Math.max(0, buffer.length - 300); index < buffer.length; index += 1) lines.push(buffer.getLine(index)?.translateToString(true) ?? "");
      while (lines.length && !lines[lines.length - 1].trim()) lines.pop();
      return lines.join("\n");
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

  const menuPath = menu && onOpenPath ? findPaths(menu.text)[0]?.path : undefined;
  const closeMenu = () => {
    setMenu(null);
    terminalRef.current?.focus();
  };
  return (
    <>
      <div
        ref={containerRef}
        role="application"
        aria-label={tx("终端", "Terminal")}
        className={`${(shown ?? active) ? "block" : "hidden"} h-full min-w-0 flex-1 overflow-hidden p-2 ${highlight ? "ring-2 ring-inset ring-primary/50" : ""}`}
        style={{ background: terminalThemes[prefs.theme]?.background }}
        onMouseDown={() => onPointer?.()}
        onClick={() => terminalRef.current?.focus()}
      />
      {menu && (
        <div className="fixed inset-0 z-[70]" onMouseDown={() => setMenu(null)} onContextMenu={(event) => { event.preventDefault(); setMenu(null); }} onKeyDown={(event) => { if (event.key === "Escape") closeMenu(); }}>
          <div
            role="menu"
            aria-label={tx("选中内容", "Selection")}
            className="fixed min-w-44 rounded-lg border bg-popover p-1 text-sm text-popover-foreground shadow-lg"
            style={{ left: Math.min(menu.x, window.innerWidth - 200), top: Math.min(menu.y, window.innerHeight - 160) }}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <button type="button" role="menuitem" autoFocus className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-muted" onClick={() => { const text = menu.text; closeMenu(); terminalRef.current?.clearSelection(); void copyText(text).then(() => toast(tx("已复制选中内容", "Selection copied")), () => toast(tx("复制失败，请用 Ctrl+C", "Copy failed; use Ctrl+C"))); }}><Copy className="h-4 w-4" />{tx("复制", "Copy")}</button>
            <button type="button" role="menuitem" className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-muted" onClick={() => { const text = menu.text; closeMenu(); askAI({ prompt: askPrompts.terminal(text), hostId: isLocalShell(hostIdRef.current) ? undefined : hostIdRef.current || undefined }); }}><Sparkles className="h-4 w-4" />{tx("问 AI", "Ask AI")}</button>
            {menuPath && <button type="button" role="menuitem" className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-muted" onClick={() => { closeMenu(); onOpenPath?.(menuPath); }}><FolderOpen className="h-4 w-4" /><span className="min-w-0 truncate">{tx("在文件管理中打开", "Open in file manager")} <code className="text-xs text-muted-foreground">{menuPath}</code></span></button>}
          </div>
        </div>
      )}
    </>
  );
});

interface TabState {
  id: string;
  title: string;
  /** Typed once when the session opens, e.g. entering a container. */
  initial?: string;
  relay?: string;
  /** A tab opened on another host than the page's; not kept across reloads. */
  hostId?: string;
  connected: boolean;
  connecting: boolean;
  label: string;
  size?: string;
  channel?: string;
  restored?: string;
}

let tabSeed = 0;

// What each terminal of a page showed, so a client restart doesn't lose it.
// Kept per page and host; leaving the page on purpose forgets it.
const scrollbackKey = (page: string, hostId: string) => `server-panel-terminal-scrollback:${page}:${hostId}`;
const scrollbackLimit = 120_000;

function readScrollback(page: string, hostId: string): Array<{ title: string; text: string }> {
  try {
    const stored = JSON.parse(window.localStorage.getItem(scrollbackKey(page, hostId)) || "[]") as Array<{ title?: unknown; text?: unknown }>;
    return Array.isArray(stored) ? stored.filter((item) => typeof item?.title === "string" && typeof item?.text === "string").slice(0, 8) as Array<{ title: string; text: string }> : [];
  } catch {
    return [];
  }
}

function writeScrollback(page: string, hostId: string, tabs: Array<{ title: string; text: string }>) {
  try {
    let budget = scrollbackLimit;
    const kept = tabs.map((tab) => {
      const text = tab.text.slice(-Math.max(0, Math.min(budget, scrollbackLimit / Math.max(1, tabs.length))));
      budget -= text.length;
      return { title: tab.title, text };
    });
    if (kept.some((tab) => tab.text.trim())) window.localStorage.setItem(scrollbackKey(page, hostId), JSON.stringify(kept));
    else window.localStorage.removeItem(scrollbackKey(page, hostId));
  } catch {
    /* Storage full or off: a restart then starts clean. */
  }
}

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
  const hostList = hosts.data?.hosts || [];
  const otherHosts = hostList.filter((item) => item.id !== hostId && item.enabled !== false);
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
  const desktop = isDesktop();
  const relayFor = () => (desktop ? newRelayId() : undefined);
  const [localShells, setLocalShells] = useState<LocalShell[]>([]);
  useEffect(() => {
    if (!desktop) return;
    const controller = new AbortController();
    void fetchLocalShells(controller.signal).then(setLocalShells);
    return () => controller.abort();
  }, [desktop]);
  const workbenchPath = useWorkbenchPath();
  const pagePath = useRef(workbenchPath || window.location.pathname).current;
  // Shells moving between windows go to the host's own terminal tab, not to a
  // general terminal page that happens to have the same host selected.
  const receivesHandoff = (id: string) => desktop && pagePath.endsWith(`/hosts/${encodeURIComponent(id)}/terminal`);
  const [tabs, setTabs] = useState<TabState[]>(() => {
    // Shells moved here from another window, or this window's own before a reload.
    const windowId = window.__SP_DESKTOP__?.windowId || "main";
    const waiting = desktop && hostId ? [...(receivesHandoff(hostId) ? takeHandoff(hostId, windowId) : []), ...takeLiveSessions(pagePath, hostId)].slice(0, 8) : [];
    if (waiting.length) return waiting.map((item) => ({ id: `tab-${(tabSeed += 1)}`, title: item.title, connected: false, connecting: false, label: "", relay: item.relay }));
    // No live shells to go back to but output from before: the client restarted.
    const earlier = desktop && hostId ? readScrollback(pagePath, hostId) : [];
    if (earlier.length) return earlier.map((item) => ({ id: `tab-${(tabSeed += 1)}`, title: item.title, connected: false, connecting: false, label: "", relay: relayFor(), restored: item.text.trim() ? item.text : undefined }));
    return [{ id: `tab-${(tabSeed += 1)}`, title: "1", connected: false, connecting: false, label: "", relay: relayFor() }];
  });
  const [activeTab, setActiveTab] = useState(tabs[0].id);
  const [searchOpen, setSearchOpen] = useState(false);
  const [searchTerm, setSearchTerm] = useState("");
  const [snippetsOpen, setSnippetsOpen] = useState(false);
  const [batchOpen, setBatchOpen] = useState(false);
  const [recordingsOpen, setRecordingsOpen] = useState(false);
  const session = useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true });
  const isAdmin = (session.data as { user?: { role?: string } } | undefined)?.user?.role === "admin";
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [pasteOpen, setPasteOpen] = useState(false);
  const [pasteText, setPasteText] = useState("");
  const handles = useRef(new Map<string, SessionHandle | null>());
  const frameRef = useRef<HTMLDivElement | null>(null);
  const keepShells = useRef(false);
  const tabsRef = useRef(tabs);
  tabsRef.current = tabs;

  // This tab is moving to another window: its shells stay in the gateway for it.
  useEffect(() => {
    if (!desktop || !hostId) return;
    const onHandoff = (event: Event) => {
      const request = (event as CustomEvent<HandoffRequest>).detail;
      if (pagePath !== request.path) return;
      storeHandoff(hostId, request.target, tabsRef.current.flatMap((tab) => tab.relay && !tab.hostId ? [{ relay: tab.relay, title: tab.title }] : []));
      keepShells.current = true;
      request.moved = `/hosts/${encodeURIComponent(hostId)}/terminal`;
    };
    window.addEventListener(TERMINAL_HANDOFF_EVENT, onHandoff);
    const onCancel = (event: Event) => {
      const request = (event as CustomEvent<HandoffRequest>).detail;
      if (pagePath !== request.path) return;
      takeHandoff(hostId, request.target);
      keepShells.current = false;
    };
    window.addEventListener(TERMINAL_HANDOFF_CANCEL_EVENT, onCancel);
    return () => {
      window.removeEventListener(TERMINAL_HANDOFF_EVENT, onHandoff);
      window.removeEventListener(TERMINAL_HANDOFF_CANCEL_EVENT, onCancel);
    };
  }, [desktop, hostId, pagePath]);

  // The page already open here picks up shells sent to this window.
  useEffect(() => {
    if (!hostId || !receivesHandoff(hostId)) return;
    const windowId = window.__SP_DESKTOP__?.windowId || "main";
    const onStorage = (event: StorageEvent) => {
      if (event.key !== handoffKey(hostId) || !event.newValue) return;
      const waiting = takeHandoff(hostId, windowId);
      if (!waiting.length) return;
      const arrived = waiting.map((item) => ({ id: `tab-${(tabSeed += 1)}`, title: item.title, connected: false, connecting: false, label: "", relay: item.relay }));
      setTabs((items) => [...items, ...arrived].slice(-8));
      setActiveTab(arrived[arrived.length - 1].id);
    };
    window.addEventListener("storage", onStorage);
    return () => window.removeEventListener("storage", onStorage);
    // receivesHandoff only reads what is listed here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [desktop, hostId, pagePath]);

  // A reload comes back to the same shells; leaving the page on purpose does not.
  useEffect(() => {
    if (desktop && hostId) saveLiveSessions(pagePath, hostId, tabs.flatMap((tab) => tab.relay && !tab.hostId ? [{ relay: tab.relay, title: tab.title }] : []));
  }, [desktop, hostId, pagePath, tabs]);
  useEffect(() => () => {
    if (desktop && hostId) saveLiveSessions(pagePath, hostId, []);
  }, [desktop, hostId, pagePath]);
  // Output is written down every few seconds; the page going away on purpose forgets it.
  const tabsRefForScrollback = useRef(tabs);
  tabsRefForScrollback.current = tabs;
  useEffect(() => {
    if (!desktop || !hostId) return;
    let unloading = false;
    const save = () => writeScrollback(pagePath, hostId, tabsRefForScrollback.current.filter((tab) => !tab.hostId).map((tab) => ({ title: tab.title, text: handles.current.get(tab.id)?.scrollback() || "" })));
    const timer = window.setInterval(save, 5_000);
    const leave = () => { unloading = true; save(); };
    window.addEventListener("pagehide", leave);
    return () => {
      window.clearInterval(timer);
      window.removeEventListener("pagehide", leave);
      if (!unloading) {
        try { window.localStorage.removeItem(scrollbackKey(pagePath, hostId)); } catch { /* optional */ }
      }
    };
  }, [desktop, hostId, pagePath]);

  useEffect(() => {
    if (!preferredHostId && !selectedHostId && hosts.data?.hosts[0]) setSelectedHostId(hosts.data.hosts[0].id, { syncUrl: false });
  }, [hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
  useEffect(() => {
    try {
      window.localStorage.setItem("server-panel-terminal-prefs-v1", JSON.stringify(prefs));
    } catch {
      /* preferences are optional */
    }
  }, [prefs]);
  // Changes made under Settings → Terminal apply to open terminals too.
  useEffect(() => {
    const onChange = (event: Event) => setPrefs((event as CustomEvent<TerminalPrefs>).detail || loadTerminalPrefs());
    window.addEventListener(terminalPrefsEvent, onChange);
    return () => window.removeEventListener(terminalPrefsEvent, onChange);
  }, []);
  // A different host starts from a single fresh session.
  const previousHost = useRef(hostId);
  useEffect(() => {
    if (previousHost.current === hostId) return;
    previousHost.current = hostId;
    const id = `tab-${(tabSeed += 1)}`;
    setTabs([{ id, title: "1", connected: false, connecting: false, label: "", relay: relayFor() }]);
    setActiveTab(id);
    setPanes(null);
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
        return [...rest, { id, title, connected: false, connecting: false, label: "", initial: command, relay: desktop ? newRelayId() : undefined }];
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
  // Two tabs side by side; the active one of them gets the keyboard.
  const [panes, setPanes] = useState<[string, string] | null>(null);
  const [broadcast, setBroadcast] = useState(false);
  const broadcastRef = useRef(broadcast);
  broadcastRef.current = broadcast;
  const [riskPrompt, setRiskPrompt] = useState<(RiskPrompt & { resolve: (ok: boolean) => void }) | null>(null);
  const [zmodem, setZmodem] = useState<(ZmodemRequest & { hostId: string; dir: string; files?: File[] }) | null>(null);
  const askRisk = useCallback((prompt: RiskPrompt) => new Promise<boolean>((resolve) => setRiskPrompt((open) => {
    // One question at a time: a second one is refused.
    if (open) {
      resolve(false);
      return open;
    }
    return { ...prompt, resolve };
  })), []);
  function answerRisk(ok: boolean) {
    riskPrompt?.resolve(ok);
    setRiskPrompt(null);
  }
  const fanOut = useCallback((from: string, data: string) => {
    if (!broadcastRef.current) return;
    for (const tab of tabsRef.current) {
      if (tab.id === from) continue;
      const handle = handles.current.get(tab.id);
      if (handle?.connected()) handle.input(data);
    }
  }, []);
  /** Shows a tab: in a split it takes the place of the pane that has the keyboard. */
  function selectTab(id: string) {
    if (panes && !panes.includes(id)) setPanes(panes[0] === activeTab ? [id, panes[1]] : [panes[0], id]);
    setActiveTab(id);
  }
  function addTab(onHost?: string) {
    if (tabs.length >= 8) {
      toast(tx("最多同时打开 8 个终端", "At most 8 terminals can be open"));
      return undefined;
    }
    const id = `tab-${(tabSeed += 1)}`;
    const used = new Set(tabs.map((tab) => tab.title));
    let index = 1;
    while (used.has(String(index))) index += 1;
    // A shell on this computer lives in the client already; it needs no relay.
    setTabs((items) => [...items, { id, title: String(index), connected: false, connecting: false, label: "", relay: isLocalShell(onHost) ? undefined : relayFor(), hostId: onHost && onHost !== hostId ? onHost : undefined }]);
    selectTab(id);
    return id;
  }
  function toggleSplit() {
    if (panes) {
      setPanes(null);
      return;
    }
    const other = tabs.filter((tab) => tab.id !== activeTab).pop();
    if (other) {
      setPanes([activeTab, other.id]);
      return;
    }
    const added = addTab();
    if (added) setPanes([activeTab, added]);
  }
  function startZmodem(tab: TabState, request: ZmodemRequest) {
    const target = tab.hostId || hostId;
    if (!target) return;
    setZmodem({ ...request, hostId: target, dir: request.cwd });
  }
  function openInFiles(target: string, path: string, files?: File[]) {
    queueFiles({ hostId: target, path, files });
    window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(target)}/files` } }));
  }
  function closeTab(id: string) {
    handles.current.get(id)?.disconnect();
    handles.current.delete(id);
    if (panes?.includes(id)) setPanes(null);
    setTabs((items) => {
      const next = items.filter((tab) => tab.id !== id);
      if (!next.length) {
        const fresh = { id: `tab-${(tabSeed += 1)}`, title: "1", connected: false, connecting: false, label: "", relay: relayFor() };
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
  const connected = Boolean(activeState?.connected);
  const iconButton = "h-8 w-8";

  return (
    // Both forms fill the page, so the terminal never sits in a page that scrolls around it.
    <div className={compact ? "flex h-full min-h-[420px] flex-col gap-2" : "flex h-full min-h-[480px] flex-col gap-4"}>
      {batchOpen && <BatchExecDialog open={batchOpen} onOpenChange={setBatchOpen} hosts={(hosts.data?.hosts || []) as Array<{ id: string; name?: string; address?: string; enabled?: boolean; os?: string }>} initialHostId={hostId || undefined} />}
      {recordingsOpen && <RecordingsDialog open={recordingsOpen} onOpenChange={setRecordingsOpen} hostId={hostId || undefined} />}
      <Dialog open={riskPrompt !== null} onOpenChange={(open) => { if (!open) answerRisk(false); }}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2"><ShieldAlert className="h-5 w-5 text-destructive" />{tx("确认执行高危命令", "Run a high-risk command?")}</DialogTitle>
            <DialogDescription>{riskPrompt ? tx("这条命令{reason}，执行后可能无法恢复。", "This command {reason}; it may not be undoable.", { reason: tx(riskPrompt.risk.zh, riskPrompt.risk.en) }) : ""}</DialogDescription>
          </DialogHeader>
          <code className="block max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-2 font-mono text-xs">{riskPrompt?.line}</code>
          {broadcast && <p className="text-xs text-amber-600 dark:text-amber-400">{tx("广播输入已开启，确认后其他终端也会执行。", "Broadcast is on: the other terminals run it too.")}</p>}
          <DialogFooter>
            <Button variant="outline" autoFocus onClick={() => answerRisk(false)}>{tx("不执行", "Don't run")}</Button>
            <Button variant="destructive" onClick={() => answerRisk(true)}>{tx("确认执行", "Run it")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={zmodem !== null} onOpenChange={(open) => { if (!open) setZmodem(null); }}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{zmodem?.files ? tx("上传拖入的文件", "Upload dropped files") : zmodem?.kind === "upload" ? tx("上传文件（rz）", "Upload a file (rz)") : tx("下载文件（sz）", "Download files (sz)")}</DialogTitle>
            <DialogDescription>{zmodem?.files ? tx("文件会在文件管理中上传到下面的目录，可以看到进度，失败可重试。", "The files upload into the folder below in the file manager, where you can follow and retry them.") : tx("网页终端不走 Zmodem 协议，已停止 {cmd}；改用面板的文件传输，不受大小限制。", "The web terminal does not speak Zmodem, so {cmd} was stopped; use the panel's file transfer instead, with no size limit.", { cmd: zmodem?.kind === "upload" ? "rz" : "sz" })}</DialogDescription>
          </DialogHeader>
          {zmodem && (
            <div className="space-y-3 text-sm">
              <label className="block space-y-1">
                <span className="text-xs text-muted-foreground">{zmodem.kind === "upload" ? tx("上传到目录", "Upload into") : tx("相对路径所在目录", "Directory for relative names")}</span>
                <input className="h-9 w-full rounded-md border bg-background px-3 font-mono text-sm" value={zmodem.dir} placeholder={tx("例如 /root（终端没有报告当前目录）", "e.g. /root (the shell did not report its directory)")} onChange={(event) => setZmodem({ ...zmodem, dir: event.target.value })} />
              </label>
              {zmodem.files && (
                <ul className="max-h-40 space-y-1 overflow-auto">
                  {zmodem.files.map((file, index) => <li key={`${file.name}-${index}`} className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-xs"><span className="min-w-0 flex-1 truncate font-mono">{file.name}</span><span className="tabular-nums text-muted-foreground">{formatBytes(file.size)}</span></li>)}
                </ul>
              )}
              {zmodem.kind === "download" && (
                <ul className="space-y-1">
                  {szFiles(zmodem.line).length === 0 && <li className="text-xs text-muted-foreground">{tx("没有从命令里读到文件名，请在文件管理中下载。", "No file names were found in the command; download from the file manager.")}</li>}
                  {szFiles(zmodem.line).map((file) => {
                    const path = resolveRemotePath(zmodem.dir.trim(), file);
                    return (
                      <li key={file} className="flex items-center gap-2 rounded-md border px-2 py-1.5">
                        <code className="min-w-0 flex-1 truncate font-mono text-xs" title={path || file}>{path || file}</code>
                        {path ? <a className="inline-flex h-7 items-center gap-1 rounded-md border px-2 text-xs hover:bg-muted" href={`/api/v8/hosts/${encodeURIComponent(zmodem.hostId)}/files/download?path=${encodeURIComponent(path)}`} download><Download className="h-3.5 w-3.5" />{tx("下载", "Download")}</a> : <span className="text-xs text-muted-foreground">{tx("先填写目录", "Enter the directory")}</span>}
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setZmodem(null)}>{t("common.cancel")}</Button>
            {zmodem?.kind === "upload" && <Button disabled={Boolean(zmodem.files) && !zmodem.dir.trim().startsWith("/")} onClick={() => { const target = zmodem; const dir = target.dir.trim(); setZmodem(null); if (dir.startsWith("/")) openInFiles(target.hostId, dir, target.files); else window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(target.hostId)}/files` } })); }}><FolderOpen className="h-4 w-4" />{zmodem.files ? tx("上传", "Upload") : tx("在文件管理中上传", "Upload in the file manager")}</Button>}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {!compact && (
        <div className="flex flex-col justify-between gap-3 md:flex-row md:items-end">
          <div>
            <p className="text-2xl font-semibold tracking-tight">{t("nav.terminal.label")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{tx("多标签交互式终端：分屏与广播输入、持久会话、快捷命令与脚本库、高危命令确认、搜索、导出日志、断线自动重连。", "Tabbed interactive terminal: split view and broadcast input, persistent sessions, snippets and the script library, high-risk command checks, search, log export and auto-reconnect.")}</p>
          </div>
          <PageBarActions>
            {!preferredHostId && (
              <select aria-label={t("common.selectHost")} value={hostId} onChange={(event) => setSelectedHostId(event.target.value)} className="h-10 rounded-md border bg-background px-3 text-sm">
                <option value="">{t("common.selectHost")}</option>
                {hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}
              </select>
            )}
          </PageBarActions>
        </div>
      )}
      {!ready && <HostAvailabilityNotice state={availabilityState} message={message} />}
      <div ref={frameRef} className={`flex min-h-0 flex-col overflow-hidden rounded-xl border bg-card shadow-sm flex-1`}>
        <div className="flex flex-wrap items-center gap-1 border-b bg-muted/40 px-2 py-1.5">
          <div className="flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
            {tabs.map((tab) => {
              const tabHost = tab.hostId ? hostList.find((item) => item.id === tab.hostId) : host;
              const tabName = tab.hostId && isLocalShell(tab.hostId) ? `${tx("本机", "Local")} ${localShellName(tab.hostId)}` : tabHost?.name || tabHost?.address || tx("终端", "Terminal");
              return (
                <div key={tab.id} className={`group flex shrink-0 items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${tab.id === activeTab ? "border-primary/40 bg-background shadow-sm" : panes?.includes(tab.id) ? "border-border bg-background/60" : "border-transparent text-muted-foreground hover:bg-background/60"}`}>
                  <button type="button" className="flex items-center gap-1.5" onClick={() => selectTab(tab.id)}>
                    {tab.connecting ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className={`h-1.5 w-1.5 rounded-full ${tab.connected ? "bg-emerald-500" : "bg-slate-400"}`} />}
                    <TerminalSquare className="h-3.5 w-3.5" />
                    <span>{tabName} #{tab.title}</span>
                  </button>
                  <button type="button" aria-label={tx("关闭标签", "Close tab")} className="rounded p-0.5 opacity-60 hover:bg-muted hover:opacity-100" onClick={() => closeTab(tab.id)}><X className="h-3 w-3" /></button>
                </div>
              );
            })}
            <Button size="icon" variant="ghost" className="h-7 w-7 shrink-0" onClick={() => addTab()} disabled={!ready} title={tx("新建终端标签", "New terminal tab")} aria-label={tx("新建终端标签", "New terminal tab")}><Plus className="h-3.5 w-3.5" /></Button>
            {(otherHosts.length > 0 || localShells.length > 0) && (
              <select aria-label={tx("在其他主机或本机打开终端", "Open a terminal on another host or this computer")} title={tx("在其他主机或本机打开终端（可分屏、广播输入）", "Open a terminal on another host or on this computer (for split view and broadcast)")} value="" onChange={(event) => { if (event.target.value) addTab(event.target.value); }} className="h-7 w-7 shrink-0 cursor-pointer appearance-none rounded-md bg-transparent text-center text-xs text-muted-foreground hover:bg-background/60">
                <option value="">⊕</option>
                {otherHosts.length > 0 && <optgroup label={tx("其他主机", "Other hosts")}>{otherHosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</optgroup>}
                {localShells.length > 0 && <optgroup label={tx("本机终端", "This computer")}>{localShells.map((kind) => <option key={kind} value={LOCAL_SHELL_PREFIX + kind}>{localShellName(LOCAL_SHELL_PREFIX + kind)}</option>)}</optgroup>}
              </select>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-0.5">
            <Button size="icon" variant={panes ? "secondary" : "ghost"} className={iconButton} onClick={toggleSplit} disabled={!ready} title={tx("左右分屏", "Split side by side")} aria-label={tx("分屏", "Split")}><Columns2 className="h-4 w-4" /></Button>
            <Button size="icon" variant={broadcast ? "secondary" : "ghost"} className={`${iconButton} ${broadcast ? "text-amber-600 dark:text-amber-400" : ""}`} onClick={() => setBroadcast((value) => !value)} disabled={tabs.length < 2} title={tx("广播输入：键入内容同时发送到所有已连接的终端标签", "Broadcast: typing goes to every connected terminal tab")} aria-label={tx("广播输入", "Broadcast input")} aria-pressed={broadcast}><Radio className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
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
            {isAdmin && <Button size="icon" variant="ghost" className={iconButton} onClick={() => setBatchOpen(true)} title={tx("在多台主机上执行", "Run on several hosts")} aria-label={tx("在多台主机上执行", "Run on several hosts")}><Layers className="h-4 w-4" /></Button>}
            {isAdmin && <Button size="icon" variant="ghost" className={iconButton} onClick={() => setRecordingsOpen(true)} title={tx("终端录像", "Terminal recordings")} aria-label={tx("终端录像", "Terminal recordings")}><Film className="h-4 w-4" /></Button>}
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
            <label className="flex items-start gap-2 sm:col-span-2" title={tx("Linux 主机需安装 tmux；同一编号的标签回到同一会话。关闭标签不会结束会话，在终端里输入 exit 结束。桌面客户端本身就会保留会话。", "Linux hosts need tmux; a tab with the same number returns to the same session. Closing a tab keeps the session; type exit to end it. The desktop client keeps its sessions anyway.")}><input type="checkbox" className="mt-0.5" checked={prefs.persistent} onChange={(event) => setPrefs((value) => ({ ...value, persistent: event.target.checked }))} /><span>{tx("持久会话（tmux）：断线或刷新后回到原来的会话", "Persistent sessions (tmux): come back to the same session after a disconnect or reload")}</span></label>
            <label className="flex items-start gap-2 sm:col-span-2"><input type="checkbox" className="mt-0.5" checked={prefs.confirmRisky} onChange={(event) => setPrefs((value) => ({ ...value, confirmRisky: event.target.checked }))} /><span>{tx("执行高危命令前确认（rm -rf /、mkfs、reboot 等）", "Confirm high-risk commands first (rm -rf /, mkfs, reboot…)")}</span></label>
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
        {broadcast && (
          <div className="flex items-center gap-2 border-b bg-amber-500/10 px-3 py-1 text-xs text-amber-700 dark:text-amber-300">
            <Radio className="h-3.5 w-3.5" />
            <span className="min-w-0 flex-1">{tx("广播输入已开启：在当前终端键入的内容会同时发送到其他 {n} 个已连接的终端。", "Broadcast is on: what you type here also goes to the {n} other connected terminals.", { n: tabs.filter((tab) => tab.id !== activeTab && tab.connected).length })}</span>
            <button type="button" className="rounded px-1.5 hover:bg-amber-500/20" onClick={() => setBroadcast(false)}>{tx("关闭", "Turn off")}</button>
          </div>
        )}
        <div className="flex min-h-0 flex-1">
          <div className={`relative flex min-w-0 flex-1 ${panes ? "gap-px bg-border" : ""} ${compact ? "min-h-[320px]" : "min-h-72"}`}>
            {hostId ? tabs.map((tab) => {
              const tabHostId = tab.hostId || hostId;
              const local = isLocalShell(tab.hostId);
              const tabHost = tab.hostId ? hostList.find((item) => item.id === tab.hostId) : host;
              const tabMode = tab.hostId ? String(tabHost?.connectionMode || "agent").toLowerCase() : mode;
              const windowsHost = local || /windows/i.test(String(tabHost?.os || ""));
              return (
                <TerminalSession
                  key={`${tabHostId}:${tab.id}`}
                  ref={(handle) => { handles.current.set(tab.id, handle); }}
                  hostId={tabHostId}
                  hostName={local ? localShellName(tabHostId) : tabHost?.name || tabHost?.address || tabHostId}
                  mode={tabMode}
                  ready={local ? true : tab.hostId ? Boolean(tabHost) : ready}
                  active={tab.id === activeTab}
                  shown={panes ? panes.includes(tab.id) : tab.id === activeTab}
                  highlight={Boolean(panes) && tab.id === activeTab}
                  prefs={prefs}
                  autoConnect
                  onState={(state) => updateTab(tab.id, state)}
                  onNeedPaste={() => setPasteOpen(true)}
                  initialCommand={tab.initial}
                  relay={tab.relay}
                  keepShells={keepShells}
                  restored={tab.restored}
                  persistSession={prefs.persistent && !windowsHost ? tmuxSession(tab.title) : undefined}
                  onRisk={askRisk}
                  onInput={(data) => fanOut(tab.id, data)}
                  onZmodem={local ? undefined : (request) => startZmodem(tab, request)}
                  onDropFiles={local || windowsHost ? undefined : (files, cwd) => setZmodem({ kind: "upload", line: "", cwd, hostId: tabHostId, dir: cwd, files })}
                  onOpenPath={local || windowsHost ? undefined : (path) => openInFiles(tabHostId, path)}
                  onPointer={() => { if (tab.id !== activeTab) setActiveTab(tab.id); }}
                />
              );
            }) : <div className="grid h-full place-items-center text-sm text-muted-foreground">{t("core.chooseHost")}</div>}
          </div>
          {snippetsOpen && <SnippetSidebar hostId={isLocalShell(activeState?.hostId) ? undefined : activeState?.hostId || hostId || undefined} isAdmin={isAdmin} connected={connected} onSend={(text) => current?.send(text)} />}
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
