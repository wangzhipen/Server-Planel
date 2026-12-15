// The code editor's terminals, under the editor: runs and the person's own
// shells in the project folder. One shows at a time; output is read every
// second while it runs, and the person can type, stop or close it.
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { ChevronDown, CornerDownLeft, OctagonX, Plus, SquareTerminal, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { appendTerminal, parseTerminalRead, parseTerminals, type PanelTerminal, type TerminalRead } from "@/lib/ai-side-panel";
import { ideBase, stripAnsi } from "@/lib/ide";
import { cn } from "@/lib/utils";

const LIST_EVERY = 5_000;
const READ_EVERY = 1_000;

/** The workspace's terminals while the panel shows, and again on tick. */
export function useIDETerminals(workspaceId: string, active: boolean, tick: number) {
  const [terminals, setTerminals] = useState<PanelTerminal[]>([]);
  useEffect(() => {
    if (!active) return;
    const controller = new AbortController();
    let timer = 0;
    async function load() {
      if (document.visibilityState !== "hidden") {
        try {
          const found = parseTerminals(workspaceId, await v8Api.call<unknown>("GET", `${ideBase(workspaceId)}/terminals`, undefined, { signal: controller.signal }));
          if (!controller.signal.aborted) setTerminals(found);
        } catch {
          // An offline computer keeps what was shown.
        }
      }
      if (!controller.signal.aborted) timer = window.setTimeout(() => void load(), LIST_EVERY);
    }
    void load();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [workspaceId, active, tick]);
  return terminals;
}

function statusOf(terminal: Pick<PanelTerminal, "alive" | "exit" | "closed">, t: ReturnType<typeof useI18n>["t"]) {
  if (terminal.alive) return t("ide.terminalLive");
  if (terminal.closed === "idle") return t("ide.terminalIdle");
  if (terminal.exit !== undefined && terminal.exit !== 0) return t("ide.terminalExit", { code: terminal.exit });
  return t("ide.terminalEnded");
}

export function IDETerminals({ workspaceId, terminals, current, onPick, onNew, onHide, onChanged }: { workspaceId: string; terminals: PanelTerminal[]; current: string; onPick: (id: string) => void; onNew: () => void; onHide: () => void; onChanged: () => void }) {
  const { t } = useI18n();
  const shown = terminals.find((item) => item.id === current) || terminals.find((item) => item.alive) || terminals[0];
  return (
    <div className="flex h-full min-h-0 flex-col bg-card" data-testid="ide-terminals">
      <div className="flex shrink-0 items-center gap-1 overflow-x-auto border-b px-2 py-1">
        <span className="mr-1 flex shrink-0 items-center gap-1 text-xs font-medium text-muted-foreground"><SquareTerminal className="h-3.5 w-3.5" />{t("ide.terminals")}</span>
        {terminals.map((terminal) => (
          <PlainButton key={terminal.id} type="button" aria-pressed={shown?.id === terminal.id} className={cn("flex max-w-[12rem] shrink-0 items-center gap-1.5 rounded px-2 py-0.5 text-xs md:min-h-0", shown?.id === terminal.id ? "bg-muted font-medium" : "text-muted-foreground hover:bg-muted/60")} title={`${terminal.dir} · ${statusOf(terminal, t)}`} onClick={() => onPick(terminal.id)}>
            <span className={cn("h-1.5 w-1.5 shrink-0 rounded-full", terminal.alive ? "bg-success" : "bg-muted-foreground/50")} aria-hidden />
            <span className="truncate">{terminal.name || t("ide.terminalUntitled")}</span>
            {terminal.runId && !terminal.runId.startsWith("you-") && <span className="rounded bg-primary/10 px-1 text-micro text-primary">AI</span>}
          </PlainButton>
        ))}
        <PlainButton type="button" className="shrink-0 rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.newTerminal")} title={t("ide.newTerminal")} onClick={onNew}><Plus className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" className="ml-auto shrink-0 rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.hidePanel")} title={t("ide.hidePanel")} onClick={onHide}><ChevronDown className="h-3.5 w-3.5" /></PlainButton>
      </div>
      {shown ? <TerminalView key={shown.id} workspaceId={workspaceId} terminal={shown} onChanged={onChanged} /> : <p className="p-3 text-xs text-muted-foreground">{t("ide.terminalsNone")}</p>}
    </div>
  );
}

function TerminalView({ workspaceId, terminal, onChanged }: { workspaceId: string; terminal: PanelTerminal; onChanged: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [text, setText] = useState("");
  const [state, setState] = useState<Pick<TerminalRead, "alive" | "exit" | "closed" | "waiting">>({ alive: terminal.alive, exit: terminal.exit, closed: terminal.closed });
  const [input, setInput] = useState("");
  const [sending, setSending] = useState(false);
  const pre = useRef<HTMLPreElement>(null);
  const stick = useRef(true);
  const path = `${ideBase(workspaceId)}/terminals/${encodeURIComponent(terminal.id)}`;

  useEffect(() => {
    const controller = new AbortController();
    let timer = 0;
    let next = -1;
    async function read() {
      let alive = true;
      try {
        const result = parseTerminalRead(await v8Api.call<unknown>("GET", `${path}?offset=${next}`, undefined, { signal: controller.signal }));
        if (controller.signal.aborted) return;
        next = result.next;
        alive = result.alive;
        if (result.text || result.fresh) setText((shown) => appendTerminal(shown, { ...result, text: stripAnsi(result.text) }));
        setState({ alive: result.alive, exit: result.exit, closed: result.closed, waiting: result.waiting });
      } catch {
        if (controller.signal.aborted) return;
      }
      if (alive) timer = window.setTimeout(() => void read(), document.visibilityState === "hidden" ? READ_EVERY * 5 : READ_EVERY);
    }
    void read();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [path]);

  useLayoutEffect(() => {
    const element = pre.current;
    if (element && stick.current) element.scrollTop = element.scrollHeight;
  }, [text]);

  async function send(body: { text?: string; key?: string; enter?: boolean; secret?: boolean }) {
    setSending(true);
    try {
      await v8Api.call("POST", `${path}/input`, body);
      stick.current = true;
    } catch (error) {
      toast(t("ide.terminalFailed"), errorMessage(error, t));
    } finally {
      setSending(false);
    }
  }

  async function close() {
    const name = terminal.name || t("ide.terminalUntitled");
    if (state.alive && !(await confirm(t("ide.terminalCloseConfirm", { name }), { confirmLabel: t("ide.terminalClose"), destructive: true }))) return;
    try {
      await v8Api.call("DELETE", path);
      onChanged();
    } catch (error) {
      toast(t("ide.terminalFailed"), errorMessage(error, t));
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      {confirmDialog}
      <pre ref={pre} onScroll={(event) => { const element = event.currentTarget; stick.current = element.scrollHeight - element.scrollTop - element.clientHeight < 24; }} className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-all bg-background/60 px-3 py-2 font-mono text-xs leading-relaxed [font-family:var(--ide-font,inherit)] [font-size:var(--ide-font-small,0.75rem)]" data-testid="ide-terminal-output">{text || t("ide.terminalEmpty")}</pre>
      <form className="flex shrink-0 items-center gap-1 border-t px-2 py-1" onSubmit={(event) => { event.preventDefault(); const value = input; setInput(""); void (value ? send({ text: value, enter: true, secret: state.waiting === "password" }) : send({ key: "Enter" })); }}>
        <span className="shrink-0 font-mono text-xs text-muted-foreground">$</span>
        <Input value={input} onChange={(event) => setInput(event.target.value)} type={state.waiting === "password" ? "password" : "text"} disabled={!state.alive} placeholder={state.waiting === "password" ? t("ide.terminalPassword") : state.alive ? t("ide.terminalInput") : statusOf(state, t)} spellCheck={false} autoComplete="off" className="h-7 flex-1 font-mono text-xs" aria-label={t("ide.terminalInput")} />
        <PlainButton type="submit" disabled={!state.alive || sending} className="rounded p-1.5 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.terminalSend")} title={t("ide.terminalSend")}><CornerDownLeft className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" disabled={!state.alive} className="rounded p-1.5 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.terminalInterrupt")} title={t("ide.terminalInterrupt")} onClick={() => void send({ key: "Ctrl+C" })}><OctagonX className="h-3.5 w-3.5" /></PlainButton>
        <PlainButton type="button" className="rounded p-1.5 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.terminalClose")} title={t("ide.terminalClose")} onClick={() => void close()}><X className="h-3.5 w-3.5" /></PlainButton>
      </form>
    </div>
  );
}
