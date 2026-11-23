// The chat's side panel (AG5): context, the run's checklist, the files its
// runs changed (with undo and commit) and how the run is going. Beside the
// chat on wide pages, a drawer from the header button otherwise. It opens by
// itself only when there is work to show; plain questions keep it shut.
import { onInboxChanged } from "@/lib/inbox";
import "@/i18n/pages/ai-side-panel";
import { lazy, Suspense, useEffect, useMemo, useRef, useState } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { AppWindow, Circle, CircleCheck, Code2, FolderGit2, GitCommitHorizontal, Loader2, Pause, Play, Square, Undo2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Drawer, DrawerContent } from "@/components/ui/drawer";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { runStatusWord, useAIRunAction } from "@/components/ai-runs";
import type { ContextUsage } from "@/components/ai-context-meter";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatElapsed } from "@/lib/ai-chat";
import { runActions, runState } from "@/lib/ai-runs";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { agentActive, agentsLive, changeIdsByWorkspace, EMPTY_PANEL, panelBrowser, panelChecklist, panelOpenByDefault, panelTick, panelWorktrees, parsePanel, runElapsedMs, type PanelFile, type RunPanel } from "@/lib/ai-side-panel";
import type { WorkspaceView } from "@/components/ai-workspace/workspace-window";
import { cn } from "@/lib/utils";
import { PanelTerminals, usePanelTerminals } from "@/pages/ai/side-panel-terminals";
import { ProjectMemoryPanel } from "@/pages/ai/side-panel-memory";
import { StagedReview } from "@/pages/ai/side-panel-review";
import "@/i18n/pages/ai-review";
import type { StagedFile } from "@/lib/ai-review";
import { PanelAgents } from "@/pages/ai/agent-table";
import { PanelWorktrees } from "@/pages/ai/side-panel-worktrees";
import "@/i18n/pages/ai-git";
import "@/i18n/pages/ai-agents";
import type { ProjectMemory } from "@/lib/ai-side-panel";
import "@/i18n/pages/ai-project-memory";
import { tokenLabel, type ChatItem } from "@/pages/ai/transcript";

// CodeMirror and the window load only when a file is opened.
const WorkspaceWindow = lazy(() => import("@/components/ai-workspace/workspace-window"));

const CHOICE_KEY = "ai-side-panel";
/** Sent on window when something outside the panel changed what it shows. */
export const PANEL_RELOAD_EVENT = "server-panel:ai-panel-reload";
/** Below this page width the panel is a drawer. */
const INLINE_WIDTH = 1100;

function readChoice(): string | null {
  try {
    return window.localStorage.getItem(CHOICE_KEY);
  } catch {
    return null;
  }
}

function writeChoice(value: "open" | "closed") {
  try {
    window.localStorage.setItem(CHOICE_KEY, value);
  } catch {
    // The choice is a convenience; the panel works without it.
  }
}

/** The panel's data and whether it shows, for the page. */
export function useSidePanel({ conversationId, items, sending, width, docked }: { conversationId: string; items: ChatItem[]; sending: boolean; width: number; docked: boolean }) {
  const tick = panelTick(items);
  // The run said it started sub-agents: fetch at once, then every few
  // seconds while one is still at work (DA5).
  const startedAgents = items.some((item) => item.pending && item.status === "agents_started");
  const query = useV8Query(
    `ai-side-panel:${conversationId}`,
    (signal) => (conversationId ? v8Api.call<unknown>("GET", `/api/v8/ai/conversations/${encodeURIComponent(conversationId)}/panel`, undefined, { signal }) : Promise.resolve(undefined)),
    [conversationId, tick, sending, startedAgents],
    { enabled: Boolean(conversationId), retry: 0, staleWhileRevalidate: true },
  );
  const panel: RunPanel = useMemo(() => (conversationId ? parsePanel(query.data) : EMPTY_PANEL), [conversationId, query.data]);
  const checklist = panelChecklist(items, panel.run);
  const browser = panelBrowser(items);
  const [choice, setChoice] = useState<string | null>(readChoice);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const inline = !docked && width >= INLINE_WIDTH;
  const open = inline ? Boolean(conversationId) && panelOpenByDefault(choice, panel, Boolean(checklist)) : drawerOpen;
  const { terminals, reloadTerminals } = usePanelTerminals(panel.workspaces, open, tick);
  const live = agentsLive(items, panel);
  const reload = query.reload;
  // Going back to a message changed the files: show it at once (DA7).
  useEffect(() => {
    const onChanged = () => reload();
    window.addEventListener(PANEL_RELOAD_EVENT, onChanged);
    return () => window.removeEventListener(PANEL_RELOAD_EVENT, onChanged);
  }, [reload]);
  // A card answered (declined in the chat, a notification or the inbox) ends
  // the run's wait on the server: show it, not a stale "waiting for you".
  useEffect(() => onInboxChanged(() => reload()), [reload]);
  useEffect(() => {
    if (!live) return;
    const timer = window.setInterval(() => reload(), 2500);
    return () => window.clearInterval(timer);
  }, [live, reload]);
  function setOpen(next: boolean) {
    if (inline) {
      const value = next ? "open" : "closed";
      writeChoice(value);
      setChoice(value);
    } else setDrawerOpen(next);
  }
  // A new chat starts with the drawer shut.
  const last = useRef(conversationId);
  useEffect(() => {
    if (last.current !== conversationId) setDrawerOpen(false);
    last.current = conversationId;
  }, [conversationId]);
  return { panel, checklist, browser, terminals, reloadTerminals, terminalSample: undefined as Record<string, string> | undefined, memorySample: undefined as ProjectMemory | undefined, reviewSample: undefined as StagedFile[] | undefined, worktreeSample: undefined as boolean | undefined, tick, conversationId, open, setOpen, inline, reload: query.reload, available: Boolean(conversationId) };
}

export type SidePanelState = ReturnType<typeof useSidePanel>;

export function SidePanel({ state, contextUsage, now, onAsk, busy }: { state: SidePanelState; contextUsage: ContextUsage | null; now: number; onAsk: (text: string) => void; busy: boolean }) {
  const { t } = useI18n();
  if (!state.available) return null;
  const body = <SidePanelBody state={state} contextUsage={contextUsage} now={now} onAsk={onAsk} busy={busy} />;
  if (state.inline) {
    if (!state.open) return null;
    return (
      <aside data-slot="ai-side-panel" aria-label={t("aiSidePanel.title")} className="flex w-80 shrink-0 flex-col border-l border-border/70 bg-card/60">
        <div className="flex h-12 shrink-0 items-center gap-1 px-3">
          <p className="flex-1 text-sm font-medium text-foreground/80">{t("aiSidePanel.title")}</p>
          <Button size="icon" variant="ghost" className="h-8 w-8" onClick={() => state.setOpen(false)} aria-label={t("aiSidePanel.close")} title={t("aiSidePanel.close")}><X className="h-4 w-4" /></Button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-3 pb-4">{body}</div>
      </aside>
    );
  }
  return (
    <Drawer open={state.open} onOpenChange={state.setOpen}>
      <DrawerContent className="flex w-[min(22rem,calc(100%-1rem))] flex-col gap-0 p-0" aria-describedby={undefined}>
        <div className="flex h-12 shrink-0 items-center gap-1 border-b px-4">
          <DialogPrimitive.Title className="flex-1 text-sm font-medium">{t("aiSidePanel.title")}</DialogPrimitive.Title>
          <DialogPrimitive.Close className="rounded-md p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground" aria-label={t("aiSidePanel.close")}><X className="h-4 w-4" /></DialogPrimitive.Close>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto px-4 pb-6">{body}</div>
      </DrawerContent>
    </Drawer>
  );
}

function Section({ title, extra, children }: { title: string; extra?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section className="border-b border-border/60 py-3 last:border-b-0">
      <div className="mb-2 flex items-center gap-2 text-xs font-medium text-muted-foreground">
        <span className="flex-1">{title}</span>
        {extra}
      </div>
      {children}
    </section>
  );
}

function SidePanelBody({ state, contextUsage, now, onAsk, busy }: { state: SidePanelState; contextUsage: ContextUsage | null; now: number; onAsk: (text: string) => void; busy: boolean }) {
  const { t } = useI18n();
  const { panel, checklist, browser } = state;
  const run = panel.run;
  const actions = run ? runActions(run) : undefined;
  const { act, busy: runBusy, confirmDialog } = useAIRunAction(state.reload);
  const compactions = Math.max(contextUsage?.compactions || 0, panel.compactions);
  return (
    <div className="text-sm">
      {confirmDialog}
      <Section title={t("aiSidePanel.context")}>
        {contextUsage ? (
          <>
            <div className="h-1.5 overflow-hidden rounded-full bg-foreground/10" aria-hidden>
              <div className={cn("h-full rounded-full", contextUsage.tokens / contextUsage.working >= 0.75 ? "bg-warning" : "bg-primary/70")} style={{ width: `${Math.min(100, Math.round((contextUsage.tokens / contextUsage.working) * 100))}%` }} />
            </div>
            <p className="mt-1.5 text-xs tabular-nums text-foreground/80">{t("aiSidePanel.contextLine", { tokens: tokenLabel(contextUsage.tokens), working: tokenLabel(contextUsage.working), percent: Math.min(100, Math.round((contextUsage.tokens / contextUsage.working) * 100)) })}</p>
            <p className="text-micro text-muted-foreground">{[compactions > 0 ? t("aiSidePanel.compactions", { n: compactions }) : "", t("aiSidePanel.nextCompaction", { tokens: tokenLabel(Math.round(contextUsage.working * 0.75)) })].filter(Boolean).join(" · ")}</p>
          </>
        ) : (
          <p className="text-xs text-muted-foreground">{compactions > 0 ? t("aiSidePanel.compactions", { n: compactions }) : t("aiSidePanel.contextIdle")}</p>
        )}
      </Section>

      {checklist && (
        <Section title={t("aiSidePanel.checklist")} extra={<span className="tabular-nums">{t("aiSidePanel.checklistCount", { done: checklist.done, total: checklist.total })}</span>}>
          <ol className="space-y-1 text-xs">
            {checklist.items.map((item, index) => (
              <li key={index} className="flex items-start gap-2">
                {item.status === "done" ? <CircleCheck className="mt-0.5 h-3.5 w-3.5 shrink-0 text-success" /> : item.status === "in_progress" && busy ? <Loader2 className="mt-0.5 h-3.5 w-3.5 shrink-0 animate-spin text-primary" /> : <Circle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-muted-foreground/60" />}
                <span className={cn("min-w-0 break-words", item.status === "done" ? "text-muted-foreground" : item.status === "skipped" ? "text-muted-foreground line-through" : item.status === "in_progress" ? "font-medium" : "text-foreground/80")}>{item.title}</span>
              </li>
            ))}
          </ol>
        </Section>
      )}

      {browser && (
        <Section
          title={t("aiSidePanel.browser")}
          extra={isDesktop() ? <PlainButton className="inline-flex items-center gap-1 text-primary hover:underline" onClick={() => desktopPost({ t: "aiBrowserShow" })}><AppWindow className="h-3.5 w-3.5" />{t("aiSidePanel.browserShow")}</PlainButton> : undefined}
        >
          <div data-testid="ai-side-panel-browser" className="space-y-0.5 text-xs">
            <p className="truncate font-medium text-foreground/90" title={browser.title || browser.url}>{browser.title || t("aiSidePanel.browserUntitled")}</p>
            <p className="truncate text-micro text-muted-foreground" title={browser.url}>{browser.url}</p>
            {browser.problems > 0 && <p className="text-micro text-destructive">{t("aiSidePanel.browserProblems", { n: browser.problems })}</p>}
          </div>
        </Section>
      )}

      {panel.agents.length > 0 && (
        <Section title={t("aiAgents.section")} extra={panel.agents.some(agentActive) ? <span className="tabular-nums">{panel.agents.filter(agentActive).length}/{panel.agents.length}</span> : undefined}>
          <PanelAgents agents={panel.agents} conversationId={state.conversationId} onChanged={state.reload} now={now} />
        </Section>
      )}

      {panelWorktrees(panel.workspaces).length > 0 && (
        <Section title={t("aiGit.worktrees")} extra={<span className="tabular-nums">{panelWorktrees(panel.workspaces).length}</span>}>
          <PanelWorktrees workspaces={panel.workspaces} files={panel.files} onAsk={onAsk} onChanged={state.reload} busy={busy} sample={state.worktreeSample} />
        </Section>
      )}

      {state.terminals.length > 0 && (
        <Section title={t("aiSidePanel.terminals")}>
          <PanelTerminals terminals={state.terminals} onChanged={state.reloadTerminals} sample={state.terminalSample} />
        </Section>
      )}

      {panel.staged > 0 && (
        <Section title={t("aiReview.section")} extra={<span className="tabular-nums">{t("aiReview.count", { n: panel.staged })}</span>}>
          <div className="space-y-3">
            {panel.workspaces.map((workspace) => (
              <StagedReview key={workspace.id} workspaceId={workspace.id} conversationId={state.conversationId} title={panel.workspaces.length > 1 ? workspace.root : undefined} tick={state.tick + ":" + panel.staged} busy={busy} onChanged={state.reload} sample={state.reviewSample} />
            ))}
          </div>
        </Section>
      )}

      <ChangedFiles state={state} onAsk={onAsk} busy={busy} />

      {panel.workspaces.length > 0 && (
        <Section title={t("aiProjectMemory.section")}>
          <div className="space-y-3">
            {panel.workspaces.map((workspace) => (
              <ProjectMemoryPanel key={workspace.id} workspaceId={workspace.id} title={panel.workspaces.length > 1 ? workspace.root : undefined} tick={state.tick} onAsk={onAsk} busy={busy} sample={state.memorySample} />
            ))}
          </div>
        </Section>
      )}

      <Section title={t("aiSidePanel.run")}>
        {run ? (
          <div className="space-y-1 text-xs">
            <p className="flex items-center gap-2">
              <span className={cn("h-2 w-2 shrink-0 rounded-full", run.live ? "bg-primary" : run.status === "done" ? "bg-success" : run.status === "attention" || run.status === "failed" ? "bg-destructive" : "bg-muted-foreground/50")} aria-hidden />
              <span className="font-medium">{runStatusWord(runState(run, now), t)}</span>
              <span className="text-muted-foreground">{t("aiSidePanel.runLine", { steps: run.steps, elapsed: formatElapsed(runElapsedMs(run, now)) })}</span>
            </p>
            {run.tokens > 0 && <p className="text-muted-foreground">{t("aiSidePanel.runTokens", { tokens: tokenLabel(run.tokens) })}</p>}
            {panel.runs > 1 && <p className="text-muted-foreground">{t("aiSidePanel.runs", { n: panel.runs })}</p>}
            {actions && (actions.pause || actions.resume || actions.cancel) && (
              <div className="flex flex-wrap gap-1.5 pt-1">
                {actions.pause && <Button size="sm" variant="outline" className="h-7" disabled={Boolean(runBusy)} onClick={() => void act(run, "pause")}><Pause className="h-3.5 w-3.5" />{t("aiRuns.pause")}</Button>}
                {actions.resume && <Button size="sm" variant="outline" className="h-7" loading={runBusy === run.id} disabled={Boolean(runBusy) || busy} onClick={() => void act(run, "resume")}><Play className="h-3.5 w-3.5" />{t("aiRuns.resume")}</Button>}
                {actions.cancel && <Button size="sm" variant="ghost" className="h-7" disabled={Boolean(runBusy)} onClick={() => void act(run, "cancel")}><Square className="h-3.5 w-3.5" />{t("aiRuns.stop")}</Button>}
              </div>
            )}
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">{t("aiSidePanel.noRun")}</p>
        )}
      </Section>
    </div>
  );
}

const KIND_TONE: Record<PanelFile["kind"], string> = { A: "text-success", M: "text-warning", D: "text-destructive", R: "text-primary" };

function ChangedFiles({ state, onAsk, busy }: { state: SidePanelState; onAsk: (text: string) => void; busy: boolean }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [reverting, setReverting] = useState("");
  const { panel } = state;
  const files = panel.files;
  const git = panel.workspaces.some((ws) => ws.git);
  const multiple = panel.workspaces.length > 1;
  const rootOf = (id: string) => panel.workspaces.find((ws) => ws.id === id)?.root || "";
  const [opened, setOpened] = useState<{ workspaceId: string; path?: string; view: WorkspaceView } | null>(null);
  const openedWorkspace = opened ? panel.workspaces.find((ws) => ws.id === opened.workspaceId) : undefined;

  async function revert(target: PanelFile | null) {
    const message = target ? t("aiSidePanel.revertFileConfirm", { path: target.path }) : t("aiSidePanel.revertConfirm", { n: files.length });
    if (!(await confirm(message, { title: t("aiSidePanel.revertConfirmTitle"), confirmLabel: target ? t("aiSidePanel.revertFile") : t("aiSidePanel.revertAll"), destructive: true }))) return;
    setReverting(target ? target.path : "*");
    const groups = target ? new Map([[target.workspaceId, target.changeIds]]) : changeIdsByWorkspace(files);
    let restored = 0;
    let skipped = 0;
    try {
      for (const [workspaceId, changeIds] of groups) {
        const response = await v8Api.call<{ result?: { restored?: unknown[]; skipped?: unknown[] } }>("POST", `/api/v8/ai/workspaces/${encodeURIComponent(workspaceId)}/revert`, { changeIds });
        restored += response?.result?.restored?.length || 0;
        skipped += response?.result?.skipped?.length || 0;
      }
      toast(t("aiSidePanel.reverted", { n: restored }), skipped > 0 ? t("aiSidePanel.revertSkipped", { n: skipped }) : undefined);
    } catch (error) {
      toast(t("aiSidePanel.revertFailed"), errorMessage(error, t));
    } finally {
      setReverting("");
      state.reload();
    }
  }

  return (
    <Section title={t("aiSidePanel.files", { n: files.length })} extra={files.length > 0 ? <span className="tabular-nums"><span className="text-success">+{panel.added}</span> <span className="text-destructive">−{panel.removed}</span></span> : undefined}>
      {confirmDialog}
      {files.length === 0 ? (
        <p className="text-xs text-muted-foreground">{t("aiSidePanel.noFiles")}</p>
      ) : (
        <>
          {!multiple && panel.workspaces[0] && <p className="mb-1.5 flex items-center gap-1.5 truncate text-micro text-muted-foreground" title={panel.workspaces[0].root}><FolderGit2 className="h-3 w-3 shrink-0" />{panel.workspaces[0].root}</p>}
          <ul className="space-y-0.5 text-xs" data-testid="side-panel-files">
            {files.map((file) => (
              <li key={file.workspaceId + file.path} className="group flex items-center gap-2 rounded-md px-1.5 py-1 hover:bg-muted">
                <span className={cn("w-3 shrink-0 font-mono font-semibold", KIND_TONE[file.kind])} title={file.kind === "R" ? t("aiSidePanel.kindR", { to: file.toPath || "" }) : t(`aiSidePanel.kind${file.kind}`)}>{file.kind}</span>
                <PlainButton type="button" className="min-w-0 flex-1 truncate text-left font-mono hover:underline md:min-h-0 md:min-w-0" aria-label={t("aiSidePanel.openFile", { path: file.path })} title={(multiple ? rootOf(file.workspaceId) + "/" : "") + file.path + (file.toPath ? ` → ${file.toPath}` : "")} onClick={() => setOpened({ workspaceId: file.workspaceId, path: file.kind === "D" ? undefined : file.kind === "R" ? file.toPath : file.path, view: file.kind === "D" ? "code" : "diff" })}>{file.path}{file.toPath ? <span className="text-muted-foreground"> → {file.toPath}</span> : null}</PlainButton>
                <span className="shrink-0 tabular-nums">
                  {file.added > 0 && <span className="text-success">+{file.added}</span>}
                  {file.removed > 0 && <span className="ml-1 text-destructive">−{file.removed}</span>}
                </span>
                <PlainButton type="button" className="shrink-0 rounded p-0.5 text-muted-foreground opacity-0 md:min-h-0 md:min-w-0 hover:bg-background hover:text-foreground focus-visible:opacity-100 group-hover:opacity-100 max-md:opacity-100" aria-label={t("aiSidePanel.revertFile")} title={t("aiSidePanel.revertFile")} disabled={Boolean(reverting) || busy} onClick={() => void revert(file)}>
                  {reverting === file.path ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Undo2 className="h-3.5 w-3.5" />}
                </PlainButton>
              </li>
            ))}
          </ul>
          <div className="mt-2 flex flex-wrap gap-1.5">
            <Button size="sm" variant="outline" className="h-7" loading={reverting === "*"} disabled={Boolean(reverting) || busy} onClick={() => void revert(null)}><Undo2 className="h-3.5 w-3.5" />{t("aiSidePanel.revertAll")}</Button>
            {git && <Button size="sm" variant="outline" className="h-7" disabled={Boolean(reverting) || busy} onClick={() => onAsk(t("aiSidePanel.commitAsk"))}><GitCommitHorizontal className="h-3.5 w-3.5" />{t("aiSidePanel.commit")}</Button>}
          </div>
        </>
      )}
      {panel.workspaces.length > 0 && (
        <div className="mt-2 flex flex-wrap gap-1.5" data-testid="side-panel-workspaces">
          {panel.workspaces.map((ws) => (
            <Button key={ws.id} size="sm" variant="outline" className="h-7 max-w-full" title={ws.root} onClick={() => setOpened({ workspaceId: ws.id, view: "code" })}><Code2 className="h-3.5 w-3.5 shrink-0" /><span className="truncate">{multiple ? t("aiSidePanel.openNamed", { name: ws.root.split("/").filter(Boolean).pop() || ws.root }) : t("aiSidePanel.openWorkspace")}</span></Button>
          ))}
        </div>
      )}
      {opened && openedWorkspace && (
        <Suspense fallback={null}>
          <WorkspaceWindow workspace={openedWorkspace} open onOpenChange={(next) => { if (!next) { setOpened(null); state.reload(); } }} initialPath={opened.path} initialView={opened.view} changes={files} onAskAI={onAsk} />
        </Suspense>
      )}
    </Section>
  );
}
