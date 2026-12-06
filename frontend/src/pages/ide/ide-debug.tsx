// Debugging: the hook that drives a session (start, wait for the program,
// step, the stack and variables, breakpoints kept per project), the side
// bar's Run and Debug view, and the debug console in the bottom panel.
import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import { ArrowDownToLine, ArrowUpFromLine, ChevronDown, ChevronRight, CircleDot, Loader2, Pause, Play, Redo2, RotateCcw, Square, SquareTerminal, Trash2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { ideBase } from "@/lib/ide";
import {
  appendOutput, breakpointCount, debugLanguageOf, defaultProgram, loadBreakpoints, loadDebugConfig, movedBreakpoints, parseScopes, parseSnapshot, parseVars,
  saveBreakpoints, saveDebugConfig, splitArgs, toggleLine, withLines,
  type Breakpoints, type DebugConfig, type DebugFrame, type DebugLanguage, type DebugRunState, type DebugScope, type DebugStop, type DebugVar,
} from "@/lib/ide-debug";
import { cn } from "@/lib/utils";

const POLL_WAIT = 4;
const KEEP_ALIVE = 60_000;

type DebugRequest = { op: string; language?: string; program?: string; args?: string[]; breakpoints?: Breakpoints; path?: string; lines?: number[]; threadId?: number; frameId?: number; ref?: number; expression?: string; wait?: number };

async function debugCall(workspaceId: string, request: DebugRequest): Promise<Record<string, unknown>> {
  const response = await v8Api.call<{ result: Record<string, unknown> }>("POST", `${ideBase(workspaceId)}/debug`, request);
  return response.result || {};
}

export type IDEDebugState = ReturnType<typeof useIDEDebug>;

/** One debugging session per project. onStopAt shows the frame's file and
 * line when the program stops. */
export function useIDEDebug(workspaceId: string, onStopAt: (frame: DebugFrame) => void) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [state, setState] = useState<DebugRunState>("none");
  const [busy, setBusy] = useState("");
  const [stop, setStop] = useState<DebugStop | null>(null);
  const [frameId, setFrameId] = useState(0);
  const [scopes, setScopes] = useState<DebugScope[] | null>(null);
  const [children, setChildren] = useState<Record<number, DebugVar[] | null>>({});
  const [output, setOutput] = useState("");
  const [install, setInstall] = useState<{ language: string; command: string } | null>(null);
  const [points, setPoints] = useState<Breakpoints>(() => (typeof window === "undefined" ? {} : loadBreakpoints(workspaceId)));
  const [config, setConfigState] = useState<DebugConfig | null>(() => (typeof window === "undefined" ? null : loadDebugConfig(workspaceId)));
  const stopAt = useRef(onStopAt);
  stopAt.current = onStopAt;
  const active = state === "starting" || state === "running" || state === "stopped";
  const activeRef = useRef(active);
  activeRef.current = active;

  const setConfig = (next: DebugConfig) => {
    setConfigState(next);
    saveDebugConfig(workspaceId, next);
  };
  const keepPoints = useCallback((next: Breakpoints) => {
    setPoints(next);
    saveBreakpoints(workspaceId, next);
  }, [workspaceId]);

  const loadScopes = useCallback(async (frame: number) => {
    setFrameId(frame);
    setScopes(null);
    try {
      const result = await debugCall(workspaceId, { op: "scopes", frameId: frame });
      setScopes(parseScopes(result.scopes));
    } catch (error) {
      setScopes([]);
      toast(t("ide.debugFailed"), errorMessage(error, t));
    }
  }, [workspaceId, t, toast]);

  /** What a request brought back: the state, output, and where it stopped. */
  const apply = useCallback((value: unknown) => {
    const snap = parseSnapshot(value);
    if (snap.output) setOutput((text) => appendOutput(text, snap.output));
    if (snap.outputDropped) setOutput((text) => appendOutput(text, `\n${t("ide.debugOutputDropped")}\n`));
    if (snap.state === "missing") {
      setInstall({ language: snap.language, command: snap.install });
      setState("none");
      return;
    }
    setState(snap.state === "ended" || snap.state === "none" ? "none" : snap.state);
    if (snap.state === "ended" || snap.state === "none") {
      if (activeRef.current || snap.state === "ended") setOutput((text) => appendOutput(text, snap.exitCode === null ? `\n${t("ide.debugEnded")}\n` : `\n${t("ide.debugExited", { code: snap.exitCode })}\n`));
      setStop(null);
      setScopes(null);
      setChildren({});
      return;
    }
    if (snap.state === "stopped" && snap.stopped) {
      setStop(snap.stopped);
      setChildren({});
      const frame = snap.stopped.frames.find((item) => !item.external) || snap.stopped.frames[0];
      if (frame) {
        if (!frame.external) stopAt.current(frame);
        void loadScopes(frame.id);
      } else {
        setScopes([]);
      }
    } else {
      setStop(null);
      setScopes(null);
    }
  }, [loadScopes, t]);

  // While the program runs, wait for it to stop, print or end.
  useEffect(() => {
    if (state !== "running") return;
    let cancelled = false;
    void (async () => {
      while (!cancelled) {
        try {
          const result = await debugCall(workspaceId, { op: "poll", wait: POLL_WAIT });
          if (cancelled) return;
          apply(result);
          if (parseSnapshot(result).state !== "running") return;
        } catch (error) {
          if (cancelled) return;
          toast(t("ide.debugFailed"), errorMessage(error, t));
          await new Promise((resolve) => setTimeout(resolve, 3000));
        }
      }
    })();
    return () => { cancelled = true; };
  }, [state, workspaceId, apply, t, toast]);

  // Paused for a while: keep the debugger from stopping as idle.
  useEffect(() => {
    if (state !== "stopped") return;
    const timer = window.setInterval(() => void debugCall(workspaceId, { op: "poll", wait: 0 }).catch(() => {}), KEEP_ALIVE);
    return () => window.clearInterval(timer);
  }, [state, workspaceId]);

  // A session left running from before (another tab, a reload).
  useEffect(() => {
    void debugCall(workspaceId, { op: "poll", wait: 0 }).then((result) => {
      const snap = parseSnapshot(result);
      if (snap.state === "running" || snap.state === "stopped") apply(result);
    }).catch(() => {});
    // Once per project.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId]);

  const start = useCallback(async (run: DebugConfig) => {
    setConfig(run);
    setInstall(null);
    setBusy("start");
    setState("starting");
    setOutput((text) => appendOutput(text, `${text ? "\n" : ""}${t("ide.debugStarting", { program: run.program || "." })}\n`));
    try {
      const result = await debugCall(workspaceId, { op: "start", language: run.language, program: run.program || ".", args: splitArgs(run.args), breakpoints: points });
      const snap = parseSnapshot(result);
      if (snap.breakpoints) {
        let next = points;
        for (const [path, lines] of Object.entries(snap.breakpoints)) if (lines.length) next = withLines(next, path, lines);
        keepPoints(next);
      }
      apply(result);
    } catch (error) {
      setState("none");
      setOutput((text) => appendOutput(text, `${errorMessage(error, t)}\n`));
      toast(t("ide.debugFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
    // setConfig only saves.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, points, apply, keepPoints, t, toast]);

  const control = useCallback(async (op: "continue" | "next" | "stepIn" | "stepOut" | "pause" | "stop") => {
    if (!activeRef.current) return;
    setBusy(op);
    try {
      const result = await debugCall(workspaceId, { op });
      if (op === "stop") {
        setState("none");
        setStop(null);
        setScopes(null);
        setOutput((text) => appendOutput(text, `\n${t("ide.debugStopped")}\n`));
      } else {
        apply(result);
      }
    } catch (error) {
      toast(t("ide.debugFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }, [workspaceId, apply, t, toast]);

  const toggleBreakpoint = useCallback(async (path: string, line: number) => {
    const lines = toggleLine(points[path] || [], line);
    keepPoints(withLines(points, path, lines));
    if (!activeRef.current) return;
    try {
      const result = await debugCall(workspaceId, { op: "breakpoints", path, lines });
      if (Array.isArray(result.lines) && lines.length) keepPoints(withLines(withLines(points, path, lines), path, result.lines.filter((item): item is number => typeof item === "number")));
    } catch (error) {
      toast(t("ide.debugFailed"), errorMessage(error, t));
    }
  }, [points, keepPoints, workspaceId, t, toast]);

  const clearBreakpoints = useCallback(async (path?: string) => {
    const files = path ? [path] : Object.keys(points);
    let next = points;
    for (const file of files) next = withLines(next, file, []);
    keepPoints(next);
    if (!activeRef.current) return;
    for (const file of files) await debugCall(workspaceId, { op: "breakpoints", path: file, lines: [] }).catch(() => {});
  }, [points, keepPoints, workspaceId]);

  const loadChildren = useCallback(async (ref: number) => {
    setChildren((map) => ({ ...map, [ref]: null }));
    try {
      const result = await debugCall(workspaceId, { op: "variables", ref });
      setChildren((map) => ({ ...map, [ref]: parseVars(result.variables) }));
    } catch (error) {
      setChildren((map) => ({ ...map, [ref]: [] }));
      toast(t("ide.debugFailed"), errorMessage(error, t));
    }
  }, [workspaceId, t, toast]);

  const evaluate = useCallback(async (expression: string) => {
    setOutput((text) => appendOutput(text, `> ${expression}\n`));
    try {
      const result = await debugCall(workspaceId, { op: "evaluate", expression, frameId });
      const answer = typeof result.error === "string" ? result.error : String(result.result ?? "");
      setOutput((text) => appendOutput(text, `${answer}\n`));
    } catch (error) {
      setOutput((text) => appendOutput(text, `${errorMessage(error, t)}\n`));
    }
  }, [workspaceId, frameId, t]);

  const moved = useCallback((from: string, to: string | null) => keepPoints(movedBreakpoints(points, from, to)), [points, keepPoints]);

  return { state, active, busy, stop, frameId, scopes, children, output, install, points, config, start, control, toggleBreakpoint, clearBreakpoints, loadScopes, loadChildren, evaluate, moved, setConfig, clearOutput: () => setOutput(""), dismissInstall: () => setInstall(null) };
}

function VarRows({ vars, depth, debug }: { vars: DebugVar[]; depth: number; debug: IDEDebugState }) {
  const [open, setOpen] = useState<Set<number>>(() => new Set());
  const { t } = useI18n();
  if (vars.length === 0) return <p className="px-2 py-0.5 text-micro text-muted-foreground" style={{ paddingLeft: `${0.5 + depth * 0.75}rem` }}>{t("ide.debugNoVars")}</p>;
  return (
    <ul>
      {vars.map((item, index) => {
        const expanded = item.ref > 0 && open.has(item.ref);
        const kids = debug.children[item.ref];
        return (
          <li key={`${item.name}:${index}`}>
            <PlainButton
              type="button"
              className="flex w-full items-start gap-1 rounded px-2 py-0.5 text-left font-mono hover:bg-muted md:min-h-0"
              style={{ paddingLeft: `${0.25 + depth * 0.75}rem` }}
              title={item.type ? `${item.type}: ${item.value}` : item.value}
              onClick={() => {
                if (!item.ref) return;
                setOpen((set) => {
                  const next = new Set(set);
                  if (next.has(item.ref)) next.delete(item.ref);
                  else {
                    next.add(item.ref);
                    if (debug.children[item.ref] === undefined) void debug.loadChildren(item.ref);
                  }
                  return next;
                });
              }}
            >
              <span className="mt-0.5 w-3 shrink-0 text-muted-foreground">{item.ref ? (expanded ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />) : null}</span>
              <span className="shrink-0 text-primary">{item.name}</span>
              <span className="min-w-0 flex-1 truncate">{item.value}</span>
            </PlainButton>
            {expanded && (kids === null || kids === undefined ? <p className="flex items-center gap-1 px-2 text-micro text-muted-foreground" style={{ paddingLeft: `${1 + depth * 0.75}rem` }}><Loader2 className="h-3 w-3 animate-spin" />{t("ide.loading")}</p> : <VarRows vars={kids} depth={depth + 1} debug={debug} />)}
          </li>
        );
      })}
    </ul>
  );
}

function Section({ title, children, action }: { title: string; children: ReactNode; action?: ReactNode }) {
  return (
    <section className="border-t px-1 py-1.5">
      <div className="flex items-center px-2 pb-1">
        <p className="flex-1 text-micro font-medium uppercase tracking-wide text-muted-foreground">{title}</p>
        {action}
      </div>
      {children}
    </section>
  );
}

/** The side bar's Run and Debug view. */
export function IDEDebugPanel({ debug, currentPath, dirty, onOpen, onInstall }: { debug: IDEDebugState; currentPath: string; dirty: number; onOpen: (path: string, line: number, column: number) => void; onInstall: (command: string) => void }) {
  const { t } = useI18n();
  const guess = debugLanguageOf(currentPath);
  const language: DebugLanguage = debug.config?.language || guess || "python";
  const [program, setProgram] = useState(() => debug.config?.program || (guess ? defaultProgram(currentPath, guess) : ""));
  const [args, setArgs] = useState(() => debug.config?.args || "");
  const [lang, setLang] = useState<DebugLanguage>(language);
  const fromFile = () => {
    const next = debugLanguageOf(currentPath);
    if (!next) return;
    setLang(next);
    setProgram(defaultProgram(currentPath, next));
  };
  const run = () => void debug.start({ language: lang, program: program.trim() || ".", args });
  const icon = "h-3.5 w-3.5";
  const tool = (op: "continue" | "next" | "stepIn" | "stepOut" | "pause" | "stop", label: string, Icon: typeof Play, disabled: boolean) => (
    <Button size="sm" variant="ghost" className="h-7 px-2" title={label} aria-label={label} disabled={disabled || Boolean(debug.busy)} onClick={() => void debug.control(op)} data-testid={`ide-debug-${op}`}><Icon className={icon} /></Button>
  );
  const paused = debug.state === "stopped";
  const files = Object.entries(debug.points).sort(([a], [b]) => a.localeCompare(b));
  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto text-xs" data-testid="ide-debug">
      {debug.active ? (
        <div className="px-2 pb-2">
          <div className="flex flex-wrap items-center gap-0.5">
            {paused ? tool("continue", `${t("ide.debugContinue")} (F5)`, Play, false) : tool("pause", t("ide.debugPause"), Pause, debug.state !== "running")}
            {tool("next", `${t("ide.debugNext")} (F10)`, Redo2, !paused)}
            {tool("stepIn", `${t("ide.debugStepIn")} (F11)`, ArrowDownToLine, !paused)}
            {tool("stepOut", `${t("ide.debugStepOut")} (Shift+F11)`, ArrowUpFromLine, !paused)}
            <Button size="sm" variant="ghost" className="h-7 px-2" title={t("ide.debugRestart")} aria-label={t("ide.debugRestart")} disabled={Boolean(debug.busy) || !debug.config} onClick={() => debug.config && void debug.control("stop").then(() => debug.config && debug.start(debug.config))}><RotateCcw className={icon} /></Button>
            {tool("stop", `${t("ide.debugStop")} (Shift+F5)`, Square, false)}
          </div>
          <p className="mt-1 flex items-center gap-1.5 text-muted-foreground" data-testid="ide-debug-state">
            {debug.state === "stopped" ? <CircleDot className="h-3 w-3 text-warning" /> : <Loader2 className="h-3 w-3 animate-spin" />}
            {debug.state === "starting" ? t("ide.debugStateStarting") : debug.state === "running" ? t("ide.debugStateRunning") : t("ide.debugStatePaused", { reason: debug.stop?.description || debug.stop?.reason || "" })}
          </p>
          {debug.stop?.text && <p className="mt-1 whitespace-pre-wrap break-words rounded bg-destructive/10 p-1.5 font-mono text-destructive">{debug.stop.text}</p>}
        </div>
      ) : (
        <div className="space-y-2 px-2 pb-2">
          <div className="flex gap-1">
            <Select value={lang} onChange={(event) => setLang(event.target.value as DebugLanguage)} className="h-7 w-24 text-xs" aria-label={t("ide.debugLanguage")}>
              <option value="python">Python</option>
              <option value="go">Go</option>
            </Select>
            <Input value={program} onChange={(event) => setProgram(event.target.value)} className="h-7 flex-1 font-mono text-xs" placeholder={lang === "go" ? t("ide.debugProgramGo") : t("ide.debugProgramPython")} aria-label={t("ide.debugProgram")} />
          </div>
          <Input value={args} onChange={(event) => setArgs(event.target.value)} className="h-7 font-mono text-xs" placeholder={t("ide.debugArgs")} aria-label={t("ide.debugArgs")} />
          <div className="flex items-center gap-1">
            <Button size="sm" className="h-7" loading={debug.busy === "start"} disabled={Boolean(debug.busy)} onClick={run} data-testid="ide-debug-start"><Play className={icon} />{t("ide.debugStart")} (F5)</Button>
            {guess && <Button size="sm" variant="ghost" className="h-7" onClick={fromFile} title={currentPath}>{t("ide.debugUseFile")}</Button>}
          </div>
          {dirty > 0 && <p className="text-warning">{t("ide.debugUnsaved", { n: dirty })}</p>}
          <p className="text-micro text-muted-foreground">{t("ide.debugHint")}</p>
          {debug.install && (
            <div className="rounded-md border border-warning/40 bg-warning/10 p-2" data-testid="ide-debug-missing">
              <div className="flex items-start gap-1">
                <p className="flex-1">{t("ide.debugMissing", { language: debug.install.language === "go" ? "Delve (dlv)" : "debugpy" })}</p>
                <PlainButton type="button" className="rounded p-0.5 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.cancel")} onClick={debug.dismissInstall}><X className="h-3 w-3" /></PlainButton>
              </div>
              <p className="mt-1 break-all font-mono">{debug.install.command}</p>
              <Button size="sm" variant="outline" className="mt-1.5 h-7" onClick={() => debug.install && onInstall(debug.install.command)}><SquareTerminal className={icon} />{t("ide.debugInstallInTerminal")}</Button>
            </div>
          )}
        </div>
      )}
      {debug.stop && (
        <Section title={t("ide.debugStack")}>
          <ul>
            {debug.stop.frames.map((frame) => (
              <li key={frame.id}>
                <PlainButton type="button" className={cn("flex w-full gap-2 rounded px-2 py-0.5 text-left hover:bg-muted md:min-h-0", frame.id === debug.frameId && "bg-muted")} title={frame.path ? `${frame.path}:${frame.line}` : frame.name} onClick={() => { void debug.loadScopes(frame.id); if (!frame.external && frame.path) onOpen(frame.path, frame.line, frame.column); }}>
                  <span className="min-w-0 flex-1 truncate font-mono">{frame.name}</span>
                  <span className={cn("shrink-0 truncate font-mono text-muted-foreground", frame.external && "opacity-60")}>{frame.path ? `${frame.path.split("/").pop()}:${frame.line}` : ""}</span>
                </PlainButton>
              </li>
            ))}
          </ul>
        </Section>
      )}
      {debug.stop && (
        <Section title={t("ide.debugVariables")}>
          {debug.scopes === null ? <p className="flex items-center gap-1 px-2 text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{t("ide.loading")}</p> : (
            <ScopeList scopes={debug.scopes} debug={debug} />
          )}
        </Section>
      )}
      <Section title={`${t("ide.debugBreakpoints")} ${breakpointCount(debug.points) || ""}`.trim()} action={files.length > 0 ? <PlainButton type="button" className="rounded p-0.5 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" title={t("ide.debugClearBreakpoints")} aria-label={t("ide.debugClearBreakpoints")} onClick={() => void debug.clearBreakpoints()}><Trash2 className="h-3 w-3" /></PlainButton> : null}>
        {files.length === 0 ? <p className="px-2 text-muted-foreground">{t("ide.debugNoBreakpoints")}</p> : (
          <ul data-testid="ide-debug-breakpoints">
            {files.flatMap(([path, lines]) => lines.map((line) => (
              <li key={`${path}:${line}`} className="group flex items-center">
                <PlainButton type="button" className="flex min-w-0 flex-1 items-center gap-1.5 rounded px-2 py-0.5 text-left hover:bg-muted md:min-h-0" onClick={() => onOpen(path, line, 1)} title={path}>
                  <span className="h-2 w-2 shrink-0 rounded-full bg-destructive" aria-hidden />
                  <span className="min-w-0 flex-1 truncate font-mono">{path.split("/").pop()}</span>
                  <span className="shrink-0 tabular-nums text-muted-foreground">{line}</span>
                </PlainButton>
                <PlainButton type="button" className="rounded p-0.5 text-muted-foreground opacity-0 hover:bg-muted group-hover:opacity-100 md:min-h-0 md:min-w-0" aria-label={t("ide.debugRemoveBreakpoint")} onClick={() => void debug.toggleBreakpoint(path, line)}><X className="h-3 w-3" /></PlainButton>
              </li>
            )))}
          </ul>
        )}
      </Section>
    </div>
  );
}

function ScopeList({ scopes, debug }: { scopes: DebugScope[]; debug: IDEDebugState }) {
  const [open, setOpen] = useState<Set<number>>(() => new Set(scopes[0] ? [scopes[0].ref] : []));
  const { t } = useI18n();
  if (scopes.length === 0) return <p className="px-2 text-muted-foreground">{t("ide.debugNoVars")}</p>;
  return (
    <ul>
      {scopes.map((scope) => {
        const expanded = open.has(scope.ref);
        const vars = scope.variables ?? debug.children[scope.ref];
        return (
          <li key={`${scope.name}:${scope.ref}`}>
            <PlainButton type="button" className="flex w-full items-center gap-1 rounded px-1 py-0.5 text-left font-medium hover:bg-muted md:min-h-0" onClick={() => setOpen((set) => {
              const next = new Set(set);
              if (next.has(scope.ref)) next.delete(scope.ref);
              else {
                next.add(scope.ref);
                if (!scope.variables && debug.children[scope.ref] === undefined) void debug.loadChildren(scope.ref);
              }
              return next;
            })}>
              {expanded ? <ChevronDown className="h-3 w-3" /> : <ChevronRight className="h-3 w-3" />}{scope.name}
            </PlainButton>
            {expanded && (vars ? <VarRows vars={vars} depth={1} debug={debug} /> : <p className="flex items-center gap-1 px-4 text-micro text-muted-foreground"><Loader2 className="h-3 w-3 animate-spin" />{t("ide.loading")}</p>)}
          </li>
        );
      })}
    </ul>
  );
}

/** The debug console: what the program printed, and expressions evaluated
 * in the paused frame. */
export function IDEDebugConsole({ debug }: { debug: IDEDebugState }) {
  const { t } = useI18n();
  const [expression, setExpression] = useState("");
  const [history, setHistory] = useState<string[]>([]);
  const [back, setBack] = useState(-1);
  const box = useRef<HTMLPreElement | null>(null);
  useEffect(() => {
    if (box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [debug.output]);
  const paused = debug.state === "stopped";
  const submit = () => {
    const text = expression.trim();
    if (!text || !paused) return;
    setHistory((list) => [text, ...list.filter((item) => item !== text)].slice(0, 50));
    setBack(-1);
    setExpression("");
    void debug.evaluate(text);
  };
  const onKey = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      event.preventDefault();
      submit();
    } else if (event.key === "ArrowUp" && history.length) {
      event.preventDefault();
      const next = Math.min(back + 1, history.length - 1);
      setBack(next);
      setExpression(history[next]);
    } else if (event.key === "ArrowDown" && back >= 0) {
      event.preventDefault();
      const next = back - 1;
      setBack(next);
      setExpression(next < 0 ? "" : history[next]);
    }
  };
  return (
    <div className="flex h-full min-h-0 flex-col text-xs" data-testid="ide-debug-console">
      <pre ref={box} className="min-h-0 flex-1 overflow-auto whitespace-pre-wrap break-words px-3 py-1.5 font-mono">{debug.output || <span className="text-muted-foreground">{t("ide.debugConsoleEmpty")}</span>}</pre>
      <div className="flex shrink-0 items-center gap-1 border-t px-2 py-1">
        <span className="font-mono text-muted-foreground">&gt;</span>
        <Input value={expression} onChange={(event) => setExpression(event.target.value)} onKeyDown={onKey} disabled={!paused} className="h-7 flex-1 font-mono text-xs" placeholder={paused ? t("ide.debugEvalHint") : t("ide.debugEvalPaused")} aria-label={t("ide.debugEval")} />
        <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" title={t("ide.debugClearConsole")} aria-label={t("ide.debugClearConsole")} onClick={debug.clearOutput}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
      </div>
    </div>
  );
}
