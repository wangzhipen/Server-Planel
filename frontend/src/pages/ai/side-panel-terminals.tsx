// The work panel's terminals (DA3): the interactive terminals of the
// conversation's workspaces, the assistant's and the person's. The person
// sees the output as it comes and can type, interrupt or close; what they
// type the assistant reads at its next look (a password stays hidden).
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronDown, ChevronRight, CornerDownLeft, Loader2, OctagonX, SquareTerminal, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { appendTerminal, parseTerminalRead, parseTerminals, type PanelTerminal, type PanelWorkspace, type TerminalRead } from "@/lib/ai-side-panel";
import { cn } from "@/lib/utils";

const LIST_EVERY = 5_000;
const READ_EVERY = 1_000;

function terminalsPath(workspaceId: string, termId?: string) {
  const base = `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId)}/terminals`;
  return termId ? `${base}/${encodeURIComponent(termId)}` : base;
}

/** The workspaces' terminals, fetched again every few seconds while the
 * panel shows and whenever tick changes. */
export function usePanelTerminals(workspaces: PanelWorkspace[], active: boolean, tick: string) {
  const [terminals, setTerminals] = useState<PanelTerminal[]>([]);
  const [round, setRound] = useState(0);
  const ids = workspaces.map((ws) => ws.id).join(",");
  useEffect(() => {
    if (!active || !ids) {
      if (!ids) setTerminals([]);
      return;
    }
    const controller = new AbortController();
    let timer = 0;
    async function load() {
      if (document.visibilityState !== "hidden") {
        const found: PanelTerminal[] = [];
        let failed = false;
        for (const id of ids.split(",")) {
          try {
            found.push(...parseTerminals(id, await v8Api.call<unknown>("GET", terminalsPath(id), undefined, { signal: controller.signal })));
          } catch {
            // A workspace whose computer is offline keeps what was shown.
            failed = true;
          }
        }
        if (controller.signal.aborted) return;
        setTerminals((shown) => (failed ? [...found, ...shown.filter((item) => !found.some((other) => other.workspaceId === item.workspaceId))] : found));
      }
      timer = window.setTimeout(() => void load(), LIST_EVERY);
    }
    void load();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [ids, active, tick, round]);
  return { terminals, reloadTerminals: () => setRound((value) => value + 1) };
}

/** The list; the newest running terminal opens by itself. */
export function PanelTerminals({ terminals, onChanged, sample }: { terminals: PanelTerminal[]; onChanged: () => void; sample?: Record<string, string> }) {
  const [expanded, setExpanded] = useState<string | null>(null);
  const shown = expanded && terminals.some((item) => item.id === expanded) ? expanded : expanded === "" ? "" : terminals.find((item) => item.alive)?.id || "";
  return (
    <ul className="space-y-1.5" data-testid="side-panel-terminals">
      {terminals.map((terminal) => (
        <TerminalItem key={terminal.workspaceId + terminal.id} terminal={terminal} open={shown === terminal.id} onToggle={() => setExpanded(shown === terminal.id ? "" : terminal.id)} onChanged={onChanged} sample={sample?.[terminal.id]} />
      ))}
    </ul>
  );
}

function statusOf(terminal: Pick<PanelTerminal, "alive" | "exit" | "closed">, t: ReturnType<typeof useI18n>["t"]) {
  if (terminal.alive) return t("aiSidePanel.terminalLive");
  if (terminal.closed === "idle") return t("aiSidePanel.terminalIdle");
  if (terminal.exit !== undefined && terminal.exit !== 0) return t("aiSidePanel.terminalExit", { code: terminal.exit });
  return t("aiSidePanel.terminalEnded");
}

function TerminalItem({ terminal, open, onToggle, onChanged, sample }: { terminal: PanelTerminal; open: boolean; onToggle: () => void; onChanged: () => void; sample?: string }) {
  const { t } = useI18n();
  const name = terminal.name || t("aiSidePanel.terminalUntitled");
  return (
    <li className="rounded-md border border-border/70 bg-background/60">
      <PlainButton type="button" className="flex w-full items-center gap-1.5 px-2 py-1.5 text-left text-xs md:min-h-0" aria-expanded={open} aria-label={t("aiSidePanel.terminalShow", { name })} onClick={onToggle}>
        {open ? <ChevronDown className="h-3.5 w-3.5 shrink-0 text-muted-foreground" /> : <ChevronRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
        <SquareTerminal className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
        <span className="min-w-0 flex-1 truncate font-medium" title={terminal.dir}>{name}</span>
        {terminal.runId && <span className="shrink-0 rounded bg-primary/10 px-1 text-micro font-medium text-primary" title={t("aiSidePanel.terminalAITitle")}>{t("aiSidePanel.terminalAI")}</span>}
        <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", terminal.alive ? "bg-success" : "bg-muted-foreground/50")} aria-hidden />
        <span className="shrink-0 text-micro text-muted-foreground">{statusOf(terminal, t)}</span>
      </PlainButton>
      {open && <TerminalOutput terminal={terminal} name={name} onChanged={onChanged} sample={sample} />}
    </li>
  );
}

function TerminalOutput({ terminal, name, onChanged, sample }: { terminal: PanelTerminal; name: string; onChanged: () => void; sample?: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [text, setText] = useState(sample ?? "");
  const [state, setState] = useState<Pick<TerminalRead, "alive" | "exit" | "closed" | "waiting">>({ alive: terminal.alive, exit: terminal.exit, closed: terminal.closed, waiting: undefined });
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const [round, setRound] = useState(0);
  const pre = useRef<HTMLPreElement>(null);
  const stick = useRef(true);

  useEffect(() => {
    if (sample !== undefined) return;
    const controller = new AbortController();
    let timer = 0;
    let next = -1;
    async function read() {
      let alive = true;
      try {
        const result = parseTerminalRead(await v8Api.call<unknown>("GET", `${terminalsPath(terminal.workspaceId, terminal.id)}?offset=${next}`, undefined, { signal: controller.signal }));
        if (controller.signal.aborted) return;
        next = result.next;
        alive = result.alive;
        if (result.text || result.fresh) setText((shown) => appendTerminal(shown, result));
        setState({ alive: result.alive, exit: result.exit, closed: result.closed, waiting: result.waiting });
      } catch {
        if (controller.signal.aborted) return;
      }
      // After the shell ends one more read is not needed.
      if (alive) timer = window.setTimeout(() => void read(), document.visibilityState === "hidden" ? READ_EVERY * 5 : READ_EVERY);
    }
    void read();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [terminal.workspaceId, terminal.id, sample, round]);

  useLayoutEffect(() => {
    const element = pre.current;
    if (element && stick.current) element.scrollTop = element.scrollHeight;
  }, [text]);

  async function send(body: { text?: string; key?: string; enter?: boolean; secret?: boolean }) {
    if (sample !== undefined) return;
    setSending(true);
    try {
      await v8Api.call("POST", `${terminalsPath(terminal.workspaceId, terminal.id)}/input`, body);
      stick.current = true;
    } catch (error) {
      toast(t("aiSidePanel.terminalFailed"), errorMessage(error, t));
    } finally {
      setSending(false);
    }
  }

  async function submit() {
    const value = input;
    setInput("");
    if (value) await send({ text: value, enter: true, secret: state.waiting === "password" });
    else await send({ key: "Enter" });
  }

  async function close() {
    if (!(await confirm(t("aiSidePanel.terminalCloseConfirm", { name }), { title: t("aiSidePanel.terminalCloseTitle"), confirmLabel: t("aiSidePanel.terminalClose"), destructive: true }))) return;
    try {
      await v8Api.call("DELETE", terminalsPath(terminal.workspaceId, terminal.id));
      setRound((value) => value + 1);
    } catch (error) {
      toast(t("aiSidePanel.terminalFailed"), errorMessage(error, t));
    }
    onChanged();
  }

  const password = state.waiting === "password";
  return (
    <div className="border-t border-border/60">
      {confirmDialog}
      <pre
        ref={pre}
        data-testid="side-panel-terminal-output"
        onScroll={(event) => {
          const element = event.currentTarget;
          stick.current = element.scrollHeight - element.scrollTop - element.clientHeight < 24;
        }}
        className="max-h-64 min-h-16 overflow-auto whitespace-pre-wrap break-all bg-muted/40 px-2 py-1.5 font-mono text-micro leading-relaxed text-foreground/90"
      >
        {text || <span className="text-muted-foreground">{t("aiSidePanel.terminalEmpty")}</span>}
      </pre>
      {state.alive ? (
        <div className="space-y-1 p-1.5">
          {password && <p className="text-micro text-warning">{t("aiSidePanel.terminalPassword")}</p>}
          <div className="flex items-center gap-1">
            <Input
              type={password ? "password" : "text"}
              autoComplete="off"
              spellCheck={false}
              value={input}
              onChange={(event) => setInput(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter" && !event.nativeEvent.isComposing) {
                  event.preventDefault();
                  void submit();
                }
              }}
              placeholder={t("aiSidePanel.terminalInput")}
              aria-label={t("aiSidePanel.terminalInput")}
              className="h-7 min-w-0 flex-1 font-mono text-xs"
            />
            <PlainButton type="button" className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground md:min-h-0 md:min-w-0" aria-label={t("aiSidePanel.terminalSend")} title={t("aiSidePanel.terminalSend")} disabled={sending} onClick={() => void submit()}>
              {sending ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <CornerDownLeft className="h-3.5 w-3.5" />}
            </PlainButton>
            <PlainButton type="button" className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground md:min-h-0 md:min-w-0" aria-label={t("aiSidePanel.terminalInterrupt")} title={t("aiSidePanel.terminalInterrupt")} disabled={sending} onClick={() => void send({ key: "Ctrl+C" })}>
              <OctagonX className="h-3.5 w-3.5" />
            </PlainButton>
            <PlainButton type="button" className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted hover:text-destructive md:min-h-0 md:min-w-0" aria-label={t("aiSidePanel.terminalClose")} title={t("aiSidePanel.terminalClose")} onClick={() => void close()}>
              <X className="h-3.5 w-3.5" />
            </PlainButton>
          </div>
        </div>
      ) : (
        <p className="px-2 py-1 text-micro text-muted-foreground">{statusOf(state, t)}</p>
      )}
    </div>
  );
}
