// One terminal: an xterm.js screen on a shell session over the panel's socket.
import { CONNECTION_BACK_EVENT, v8WebSocketURL } from "@/lib/network";
import { forwardRef, useCallback, useEffect, useRef, useState } from "react";
import { hasFolder, takeDropEntries } from "@/lib/drop-folders";
import { findPaths } from "@/lib/pending-files";
import { newRelayId } from "@/lib/terminal-handoff";
import { v8TerminalURL } from "@/api/v8";
import { terminalOutputFromFrame } from "@/api/terminal";
import { Terminal as XTerm } from "@xterm/xterm";
import { useI18n } from "@/i18n";
import { useToast } from "@/components/ui/toast";
import { useWorkbenchVisible, useWorkbenchFocused } from "@/layouts/workbench-context";
import { copyText } from "@/lib/clipboard";
import { terminalFonts, terminalThemes, type TerminalPrefs } from "@/lib/terminal-prefs";
import { riskInText, riskOf, submitsLine, zmodemStart, ZMODEM_CANCEL } from "@/lib/terminal-guard";
import "@xterm/xterm/css/xterm.css";
import { object, readClipboard, type RiskPrompt, type ZmodemRequest } from "@/pages/terminal/terminal-shared";
import { useSessionHandle } from "@/pages/terminal/session-handle";
import { SelectionMenu } from "@/pages/terminal/selection-menu";
import "@/i18n/pages/terminal-session";

/** The command line under the cursor as shown on screen, wrapped rows joined. */
function screenLine(terminal: XTerm) {
  const buffer = terminal.buffer.active;
  let row = buffer.baseY + buffer.cursorY;
  while (row > 0 && buffer.getLine(row)?.isWrapped) row -= 1;
  let text = buffer.getLine(row)?.translateToString(true) ?? "";
  for (let next = row + 1; buffer.getLine(next)?.isWrapped; next += 1) text += buffer.getLine(next)?.translateToString(true) ?? "";
  return text;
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
  onDropFiles?: (files: File[], cwd: string, entries?: FileSystemEntry[]) => void;
  /** An absolute path Ctrl+clicked in the output. */
  onOpenPath?: (path: string) => void;
  onPointer?: () => void;
}

export const TerminalSession = forwardRef<SessionHandle, SessionProps>(function TerminalSession({ hostId, hostName, mode, ready, active, prefs, autoConnect, onState, onNeedPaste, initialCommand, relay, keepShells, restored, shown, highlight, persistSession, onRisk, onInput, onZmodem, onDropFiles, onOpenPath, onPointer }, ref) {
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
  const channelRef = useRef("");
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

  // The last state reported, so a resize can report the new size with it
  // (the footer kept 82×24 after the split closed; found in acceptance, r390).
  const lastStateRef = useRef<{ connected: boolean; connecting: boolean; label: string } | null>(null);
  const report = useCallback((connected: boolean, connecting: boolean, label: string) => {
    lastStateRef.current = { connected, connecting, label };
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
    const last = lastStateRef.current;
    if (terminal && last) onStateRef.current({ ...last, size: `${terminal.cols}×${terminal.rows}`, channel: channelRef.current });
  }, [sendFrame]);
  const resizeRef = useRef(resize);
  resizeRef.current = resize;

  const disconnect = useCallback((byUser = true) => {
    userClosedRef.current = byUser;
    window.clearTimeout(connectionTimer.current);
    window.clearTimeout(retryTimer.current);
    inputReadyRef.current = false;
    generationRef.current += 1;
    sendFrame({ type: "relay-close" });
    socketRef.current?.close();
    socketRef.current = null;
    report(false, false, byUser ? t("terminalSession.disconnected") : t("terminalSession.connectionLost"));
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
    window.clearTimeout(connectionTimer.current);
    report(false, true, t("terminalSession.connecting"));
    const socket = new WebSocket(v8WebSocketURL(v8TerminalURL(hostId, mode) + (relayRef.current ? `&relay=${relayRef.current}` : "")));
    socketRef.current = socket;
    connectionTimer.current = window.setTimeout(() => {
      if (generation !== generationRef.current || inputReadyRef.current) return;
      socket.close();
      report(false, false, t("terminalSession.timedOut"));
    }, 90000);
    // A busy Windows host can need half a minute or more to start PowerShell.
    const slowStartTimer = window.setTimeout(() => {
      if (generation !== generationRef.current || inputReadyRef.current) return;
      report(false, true, t("terminalSession.hostIsSlowWaiting"));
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
        report(false, false, t("terminalSession.openInAnotherWindow"));
        return;
      }
      if (frame.type === "opened") {
        window.clearTimeout(connectionTimer.current);
        inputReadyRef.current = true;
        retryRef.current = 0;
        const transport = String(frame.transport || (mode === "direct" ? "SSH" : "Agent"));
        setChannel(transport);
        channelRef.current = transport;
        resize();
        report(true, false, t("terminalSession.connected"));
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
        report(false, false, frame.type === "exit" ? t("terminalSession.sessionExited") + (frame.exitCode !== undefined ? ` (${String(frame.exitCode)})` : "") : t("terminalSession.sessionEnded"));
        terminalRef.current?.write(`\r\n\x1b[90m[${t("terminalSession.sessionEndedClickReconnect")}]\x1b[0m\r\n`);
        socket.close();
        return;
      }
      // The panel dropped old output the browser could not keep up with (T-01).
      if (frame.type === "omitted") {
        const kib = Math.max(1, Math.round(Number(frame.bytes) / 1024));
        terminalRef.current?.write(`\r\n\x1b[0m\x1b[33m[${t("inspectionFixes.outputOmitted", { size: kib >= 1024 ? `${(kib / 1024).toFixed(1)} MB` : `${kib} KB` })}]\x1b[0m\r\n`);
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
        report(false, false, t("terminalSession.failed"));
        toast(t("terminalSession.terminalConnectionFailed"), String(frame.error || t("core.sessionFailed")));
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
          ? t("terminalSession.connectionLostReconnectingIn", { s: Math.round(delay / 1000), n: retryRef.current })
          : t("terminalSession.connectionLostTryingAgain"));
        if (wasReady) terminalRef.current?.write(`\r\n\x1b[33m[${t("terminalSession.connectionLostReconnecting")}]\x1b[0m\r\n`);
        retryTimer.current = window.setTimeout(connect, delay);
        return;
      }
      if (!userClosedRef.current) report(false, false, t("terminalSession.connectionLost"));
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
      terminal.write(`${lines}\r\n\x1b[90m──── ${t("terminalSession.theClientRestartedConnected")} ────\x1b[0m\r\n`);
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
      // B9-05: the shell could open before this addon loaded and keep
      // xterm's default 80×24 while the window showed ~58 columns, so long
      // lines wrapped wrongly until a manual resize. Fit and tell the shell,
      // and again once web fonts settle (they change the cell width).
      resizeRef.current();
      void document.fonts?.ready.then(() => { if (!disposed) resizeRef.current(); });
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
        toast(t("terminalSession.copied"));
        return false;
      }
      if (event.ctrlKey && event.shiftKey && key === "c") {
        // Ctrl+Shift+C would open the browser's inspector; copy explicitly.
        event.preventDefault();
        const selection = terminal.getSelection();
        if (selection) void copyText(selection).then(() => toast(t("terminalSession.copied")), () => toast(t("terminalSession.copyFailedUseCtrl")));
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
        let dir = decodeURIComponent(new URL(value).pathname);
        if (/^\/[A-Za-z]:\//.test(dir)) {
          dir = dir.slice(1).replace(/\//g, "\\");
        }
        cwdRef.current = dir;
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
      // Entries can only be taken while the event runs; a drop with a folder in
      // it goes over as entries, plain files as before.
      const entries = takeDropEntries(items);
      onDropFilesRef.current(files, cwdRef.current, hasFolder(entries) ? entries : undefined);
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
          hover: () => { container.title = t("terminalSession.ctrlClickToOpen"); },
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

  useSessionHandle(ref, { terminalRef, searchRef, inputReadyRef, guardedSendRef, retryRef, sendFrame, connect, disconnect, hostId, hostName, onNeedPaste, toast, tx, live: active && visible && focused });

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
        aria-label={t("terminalSession.terminal")}
        className={`${(shown ?? active) ? "block" : "hidden"} h-full min-w-0 flex-1 overflow-hidden p-2 ${highlight ? "ring-2 ring-inset ring-primary/50" : ""}`}
        style={{ background: terminalThemes[prefs.theme]?.background }}
        onMouseDown={() => onPointer?.()}
        onClick={() => terminalRef.current?.focus()}
      />
      {menu && <SelectionMenu menu={menu} path={menuPath} hostId={hostIdRef.current} onDismiss={() => setMenu(null)} onClose={closeMenu} onClearSelection={() => terminalRef.current?.clearSelection()} onOpenPath={onOpenPath} />}
    </>
  );
});
