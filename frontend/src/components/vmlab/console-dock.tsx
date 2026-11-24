import { useEffect, useRef, useState } from "react";
import { ClipboardPaste, Loader2, Maximize2, Minimize2, TerminalSquare, X } from "lucide-react";
import { Terminal as XTerm } from "@xterm/xterm";
import "@xterm/xterm/css/xterm.css";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { loadTerminalPrefs, terminalFonts, terminalThemes } from "@/lib/terminal-prefs";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";

// Consoles of the VM lab: embedded in the page, several open at once as
// tabs, each kept connected while another tab is shown.

export type ConsoleStatus = "connecting" | "open" | "closed" | "failed";

/** What a console needs from its lab: how to reach the machine. */
export type ConsoleLink = {
  open: (handlers: { output: (data: string | Uint8Array) => void; note: (text: string, error?: boolean) => void; status: (status: ConsoleStatus) => void }) => {
    input: (data: string) => void;
    resize: (cols: number, rows: number) => void;
    close: () => void;
  };
  /** A grey line shown before the connection. */
  intro?: string;
};

/** JSON frames: {type: input|resize|output|error|exit}. Used by the lab on this computer. */
export function jsonFrameLink(url: string, intro?: string, ended = "Connection ended"): ConsoleLink {
  return {
    intro,
    open: ({ output, note, status }) => {
      const socket = new WebSocket(url);
      const send = (frame: Record<string, unknown>) => { if (socket.readyState === WebSocket.OPEN) socket.send(JSON.stringify(frame)); };
      let size: [number, number] | null = null;
      socket.onopen = () => { status("open"); if (size) send({ type: "resize", cols: size[0], rows: size[1] }); };
      socket.onmessage = (event) => {
        try {
          const frame = JSON.parse(String(event.data)) as { type: string; data?: string; error?: string };
          if (frame.type === "output" && frame.data) output(frame.data);
          else if (frame.type === "error") note(frame.error || "", true);
          else if (frame.type === "exit") note(ended);
        } catch { /* not a frame */ }
      };
      socket.onerror = () => status("failed");
      socket.onclose = () => status("closed");
      return {
        input: (data) => send({ type: "input", data }),
        resize: (cols, rows) => { size = [cols, rows]; send({ type: "resize", cols, rows }); },
        close: () => socket.close(),
      };
    },
  };
}

/** Raw bytes both ways. Used by the panel server's KVM serial console. */
export function binaryLink(url: string, intro?: string): ConsoleLink {
  return {
    intro,
    open: ({ output, status }) => {
      const socket = new WebSocket(url);
      socket.binaryType = "arraybuffer";
      socket.onopen = () => status("open");
      socket.onmessage = (event) => {
        if (event.data instanceof ArrayBuffer) output(new Uint8Array(event.data));
        else if (event.data instanceof Blob) void event.data.arrayBuffer().then((data) => output(new Uint8Array(data)));
        else output(String(event.data));
      };
      socket.onerror = () => status("failed");
      socket.onclose = () => status("closed");
      return {
        input: (data) => { if (socket.readyState === WebSocket.OPEN) socket.send(data); },
        resize: () => undefined,
        close: () => socket.close(),
      };
    },
  };
}

/** One terminal on one connection; reconnects when `generation` changes. */
export function LabTerminal({ link, generation, onStatus, className, fontSize = 13, onInput }: { link: ConsoleLink; generation: number; onStatus: (status: ConsoleStatus) => void; className?: string; fontSize?: number; onInput?: (send: ((data: string) => void) | null) => void }) {
  const container = useRef<HTMLDivElement>(null);
  const terminalRef = useRef<{ terminal: XTerm; resize: () => void } | null>(null);
  const fontRef = useRef(fontSize);
  fontRef.current = fontSize;
  const inputRef = useRef(onInput);
  inputRef.current = onInput;
  const linkRef = useRef(link);
  linkRef.current = link;
  const statusRef = useRef(onStatus);
  statusRef.current = onStatus;
  useEffect(() => {
    const element = container.current;
    if (!element) return;
    let disposed = false;
    const prefs = loadTerminalPrefs();
    const terminal = new XTerm({ cursorBlink: true, scrollback: 5000, fontSize: fontRef.current, fontFamily: terminalFonts[prefs.font]?.family || terminalFonts.default.family, theme: (terminalThemes[prefs.theme] ?? terminalThemes.stone).theme });
    terminal.open(element);
    const current = linkRef.current;
    if (current.intro) terminal.writeln(`\x1b[90m${current.intro}\x1b[0m`);
    statusRef.current("connecting");
    const session = current.open({
      output: (data) => { if (!disposed) terminal.write(data); },
      note: (text, error) => { if (!disposed) terminal.writeln(`\r\n\x1b[${error ? 31 : 90}m${text}\x1b[0m`); },
      status: (status) => { if (!disposed) { statusRef.current(status); if (status === "open") terminal.focus(); } },
    });
    let fit: { fit: () => void } | null = null;
    const resize = () => {
      if (!element.offsetParent) return; // hidden tab
      fit?.fit();
      session.resize(terminal.cols, terminal.rows);
    };
    const input = terminal.onData((data) => session.input(data));
    terminalRef.current = { terminal, resize };
    inputRef.current?.((data) => session.input(data));
    void import("@xterm/addon-fit").then(({ FitAddon }) => {
      if (disposed) return;
      const addon = new FitAddon();
      terminal.loadAddon(addon);
      fit = addon;
      resize();
    });
    const observer = new ResizeObserver(() => resize());
    observer.observe(element);
    return () => {
      disposed = true;
      terminalRef.current = null;
      inputRef.current?.(null);
      observer.disconnect();
      input.dispose();
      session.close();
      terminal.dispose();
    };
  }, [generation]);
  useEffect(() => {
    const current = terminalRef.current;
    if (!current || current.terminal.options.fontSize === fontSize) return;
    current.terminal.options.fontSize = fontSize;
    current.resize();
  }, [fontSize]);
  return <div ref={container} className={cn("min-h-0 overflow-hidden rounded-lg p-2", className)} style={{ background: (terminalThemes[loadTerminalPrefs().theme] ?? terminalThemes.stone).background }} />;
}

const fontKey = "server-panel-vmlab-console-font";

export type ConsoleTab = { key: string; title: string; subtitle?: string; link: ConsoleLink };

/** Remembers which consoles are open; give it to a ConsoleDock. */
export function useConsoleTabs() {
  const [tabs, setTabs] = useState<ConsoleTab[]>([]);
  const [active, setActive] = useState("");
  return {
    tabs,
    active,
    setActive,
    open: (tab: ConsoleTab) => {
      setTabs((current) => (current.some((item) => item.key === tab.key) ? current : [...current, tab]));
      setActive(tab.key);
    },
    close: (key: string) => {
      setTabs((current) => {
        const next = current.filter((item) => item.key !== key);
        setActive((was) => (was === key ? next[next.length - 1]?.key || "" : was));
        return next;
      });
    },
    closeAll: () => { setTabs([]); setActive(""); },
  };
}

const statusLook: Record<ConsoleStatus, "success" | "secondary" | "default" | "danger"> = { open: "success", closed: "secondary", connecting: "default", failed: "danger" };

/**
 * The open consoles as tabs, in the page. Every tab stays connected while
 * another is shown; "Expand" fills the window.
 */
export function ConsoleDock({ tabs, active, onActive, onClose, onCloseAll, className }: {
  tabs: ConsoleTab[]; active: string; onActive: (key: string) => void; onClose: (key: string) => void; onCloseAll: () => void; className?: string;
}) {
  const { tx } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const [status, setStatus] = useState<Record<string, ConsoleStatus>>({});
  const [generation, setGeneration] = useState<Record<string, number>>({});
  const [autoRetries, setAutoRetries] = useState<Record<string, number>>({});
  const [pasteNotice, setPasteNotice] = useState("");
  const [fontSize, setFontSize] = useState(() => { try { return Math.min(22, Math.max(10, Number(window.localStorage.getItem(fontKey)) || 13)); } catch { return 13; } });
  const senders = useRef<Record<string, (data: string) => void>>({});
  const [pasting, setPasting] = useState(false);
  const zoom = (step: number) => setFontSize((value) => { const next = Math.min(22, Math.max(10, value + step)); try { window.localStorage.setItem(fontKey, String(next)); } catch { /* not kept */ } return next; });
  const sendSpecial = (key: string, seq: string) => { const send = senders.current[key]; if (send) send(seq); };
  // Pasting sends the text in pieces with short gaps: a serial console or a
  // slow shell drops characters from one large write.
  const paste = async (key: string) => {
    const send = senders.current[key];
    if (!send) return;
    setPasteNotice("");
    let text = "";
    try { text = await navigator.clipboard.readText(); } catch { setPasteNotice(tx("浏览器拒绝读取剪贴板，请直接在终端内按 Ctrl+Shift+V 或右键粘贴", "Clipboard permission denied; use Ctrl+Shift+V or right-click inside the terminal")); return; }
    text = text.replace(/\r\n?/g, "\n").replace(/\n/g, "\r");
    if (!text) return;
    setPasting(true);
    try {
      for (let at = 0; at < text.length; at += 256) {
        send(text.slice(at, at + 256));
        if (text.length > 256) await new Promise((done) => setTimeout(done, 30));
      }
    } finally {
      setPasting(false);
    }
  };
  // Auto-reconnect up to 3 times with 3s backoff when a console drops (e.g. VM reboot).
  useEffect(() => {
    const timers: number[] = [];
    for (const tab of tabs) {
      const st = status[tab.key];
      const count = autoRetries[tab.key] || 0;
      if ((st === "closed" || st === "failed") && count < 3) {
        timers.push(window.setTimeout(() => {
          setAutoRetries((c) => ({ ...c, [tab.key]: (c[tab.key] || 0) + 1 }));
          setGeneration((c) => ({ ...c, [tab.key]: (c[tab.key] || 0) + 1 }));
        }, 3000));
      }
    }
    return () => { timers.forEach((id) => window.clearTimeout(id)); };
  }, [tabs, status, autoRetries]);
  useEffect(() => {
    if (!expanded) return;
    const key = (event: KeyboardEvent) => { if (event.key === "Escape" && event.shiftKey) setExpanded(false); };
    window.addEventListener("keydown", key);
    return () => window.removeEventListener("keydown", key);
  }, [expanded]);
  if (tabs.length === 0) return null;
  const shown = tabs.find((tab) => tab.key === active) || tabs[0];
  const label = (value: ConsoleStatus | undefined) => ({ open: tx("已连接", "Connected"), closed: tx("已断开", "Closed"), failed: tx("连接失败", "Failed"), connecting: tx("连接中", "Connecting") })[value || "connecting"];
  return (
    <section aria-label={tx("控制台", "Consoles")} className={cn("flex flex-col rounded-xl border bg-card p-2", expanded ? "fixed inset-x-2 bottom-2 z-50 bg-background shadow-elev3" : "h-[min(70vh,560px)]", className)}
      // Below the client's title bar, which stays usable while expanded.
      style={expanded ? { top: "calc(var(--panel-viewport-top, 0px) + 0.5rem)" } : undefined}>
      <div className="flex items-center gap-1 overflow-x-auto pb-2">
        {tabs.map((tab) => (
          <div key={tab.key} className={cn("flex shrink-0 items-center gap-1.5 rounded-lg border px-2 py-1 text-xs", tab.key === shown.key ? "border-primary/40 bg-primary/10" : "hover:bg-muted")}>
            <PlainButton type="button" className="flex items-center gap-1.5" onClick={() => onActive(tab.key)}>
              <span className="status-dot" data-status={({ open: "online", connecting: "busy", failed: "offline", closed: "idle" } as const)[status[tab.key] || "connecting"]} />
              <span className="font-medium">{tab.title}</span>{tab.subtitle && <span className="text-muted-foreground">{tab.subtitle}</span>}
            </PlainButton>
            <PlainButton type="button" aria-label={tx("关闭", "Close")} className="text-muted-foreground hover:text-foreground" onClick={() => onClose(tab.key)}><X className="h-3 w-3" /></PlainButton>
          </div>
        ))}
        <span className="ml-auto flex shrink-0 items-center gap-1 pl-2">
          <Badge variant={statusLook[status[shown.key] || "connecting"]}>{label(status[shown.key])}</Badge>
          {(status[shown.key] === "closed" || status[shown.key] === "failed") && (
            <Button size="sm" variant="outline" className="h-7 px-2 text-xs" onClick={() => { setAutoRetries((c) => ({ ...c, [shown.key]: 0 })); setGeneration((current) => ({ ...current, [shown.key]: (current[shown.key] || 0) + 1 })); }}>{tx("重新连接", "Reconnect")}</Button>
          )}
          <Button size="sm" variant="ghost" className="h-7 px-1.5 font-mono text-xs" title={tx("发送 Ctrl+C 中断当前命令", "Send Ctrl+C")} disabled={status[shown.key] !== "open"} onClick={() => sendSpecial(shown.key, "\x03")}>^C</Button>
          <Button size="sm" variant="ghost" className="h-7 px-1.5 font-mono text-xs" title={tx("发送 Ctrl+D 退出当前会话", "Send Ctrl+D")} disabled={status[shown.key] !== "open"} onClick={() => sendSpecial(shown.key, "\x04")}>^D</Button>
          <Button size="icon" variant="ghost" className="h-7 w-7 text-xs" title={tx("缩小字号", "Smaller text")} aria-label={tx("缩小字号", "Smaller text")} disabled={fontSize <= 10} onClick={() => zoom(-1)}>A-</Button>
          <span className="num w-5 text-center text-micro text-muted-foreground">{fontSize}</span>
          <Button size="icon" variant="ghost" className="h-7 w-7 text-xs" title={tx("放大字号", "Larger text")} aria-label={tx("放大字号", "Larger text")} disabled={fontSize >= 22} onClick={() => zoom(1)}>A+</Button>
          <Button size="icon" variant="ghost" className="h-7 w-7" title={tx("粘贴剪贴板（大段文本分批发送，不丢字）", "Paste the clipboard (long text is sent in pieces so nothing is lost)")} aria-label={tx("粘贴", "Paste")} disabled={pasting || status[shown.key] !== "open"} onClick={() => void paste(shown.key)}>
            {pasting ? <Loader2 className="h-4 w-4 animate-spin" /> : <ClipboardPaste className="h-4 w-4" />}
          </Button>
          <Button size="icon" variant="ghost" className="h-7 w-7" title={expanded ? tx("还原（Shift+Esc）", "Restore (Shift+Esc)") : tx("铺满窗口", "Fill the window")} aria-label={expanded ? tx("还原", "Restore") : tx("铺满窗口", "Fill the window")} onClick={() => setExpanded((value) => !value)}>
            {expanded ? <Minimize2 className="h-4 w-4" /> : <Maximize2 className="h-4 w-4" />}
          </Button>
          <Button size="icon" variant="ghost" className="h-7 w-7" title={tx("关闭全部控制台", "Close all consoles")} aria-label={tx("关闭全部控制台", "Close all consoles")} onClick={() => { setExpanded(false); onCloseAll(); }}><X className="h-4 w-4" /></Button>
        </span>
      </div>
      {pasteNotice && <p className="mb-1.5 rounded-md bg-muted/60 px-2.5 py-1 text-xs text-muted-foreground">{pasteNotice}</p>}
      <div className="relative min-h-0 flex-1">
        {tabs.map((tab) => (
          <LabTerminal key={tab.key} link={tab.link} generation={generation[tab.key] || 0} fontSize={fontSize}
            onInput={(send) => { if (send) senders.current[tab.key] = send; else delete senders.current[tab.key]; }} className={cn("absolute inset-0", tab.key !== shown.key && "invisible")}
            onStatus={(next) => { if (next === "open") setAutoRetries((c) => (c[tab.key] ? { ...c, [tab.key]: 0 } : c)); setStatus((current) => (current[tab.key] === next ? current : { ...current, [tab.key]: next })); }} />
        ))}
      </div>
    </section>
  );
}

/** Empty state for a console tab when nothing is open. */
export function ConsoleHint({ children }: { children: React.ReactNode }) {
  return <p className="flex items-center gap-2 rounded-xl border border-dashed p-6 text-sm text-muted-foreground"><TerminalSquare className="h-4 w-4" />{children}</p>;
}
