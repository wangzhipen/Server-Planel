// The workspace window (AG6): the files of a workspace on its host, an
// editor with tabs, the assistant's changes against how the files were, and
// the preview. Loaded only when opened (CodeMirror comes with it).
import "@/i18n/pages/ai-workspace";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import * as DialogPrimitive from "@radix-ui/react-dialog";
import { ChevronDown, ChevronRight, Circle, ExternalLink, File, Folder, FolderTree, Hammer, Loader2, Rocket, RefreshCw, Save, Sparkles, Square, Wand2, X } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { PlainButton } from "@/components/ui/plain-button";
import { Segmented } from "@/components/ui/segmented";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { closeTab, isDirty, openTab, parseTree, previewHref, updateTab, type EditorTab, type TreeEntry } from "@/lib/ai-workspace";
import type { PanelFile, PanelWorkspace } from "@/lib/ai-side-panel";
import { cn } from "@/lib/utils";
import { CodeEditor, DiffView } from "@/components/ai-workspace/code-editor";
import type { EditorLSP } from "@/components/ai-workspace/editor-lsp";
import { lspLanguage, type LSPExtra, type LSPOp, type LSPStatus } from "@/lib/ai-lsp";

export type WorkspaceView = "code" | "diff" | "preview";

type Preview = { token: string; url: string; kind: string; port?: number; command?: string };

const base = (id: string) => `/api/v8/ai/workspaces/${encodeURIComponent(id)}`;

type RawFile = { path: string; content: string; hash: string; binary?: boolean; exists?: boolean };

async function readRaw(workspaceId: string, query: Record<string, string>): Promise<RawFile> {
  const response = await v8Api.call<{ file: RawFile }>("GET", `${base(workspaceId)}/raw?${new URLSearchParams(query).toString()}`);
  return response.file;
}

export default function WorkspaceWindow({ workspace, open, onOpenChange, initialPath, initialView = "code", changes, onAskAI }: { workspace: PanelWorkspace; open: boolean; onOpenChange: (open: boolean) => void; initialPath?: string; initialView?: WorkspaceView; changes: PanelFile[]; onAskAI: (text: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [view, setView] = useState<WorkspaceView>(initialView);
  const [tabs, setTabs] = useState<EditorTab[]>([]);
  const [active, setActive] = useState("");
  const [busy, setBusy] = useState("");
  const [conflict, setConflict] = useState("");
  /** Narrow screens show the tree over the editor. */
  const [treeOpen, setTreeOpen] = useState(!initialPath);
  const marks = useMemo(() => new Map(changes.filter((file) => file.workspaceId === workspace.id).map((file) => [file.path, file])), [changes, workspace.id]);
  const name = workspace.root.split("/").filter(Boolean).pop() || workspace.root;
  // Language servers (DA8): by language, as the endpoint last answered.
  const [lspState, setLspState] = useState<Record<string, LSPStatus>>({});
  const [lspBusy, setLspBusy] = useState(false);
  const [reveal, setReveal] = useState<{ path: string; line: number; column: number; seq: number }>();
  const [revision, setRevision] = useState(0);
  const tabsRef = useRef(tabs);
  tabsRef.current = tabs;

  const openFile = useCallback(async (path: string) => {
    setActive(path);
    if (tabs.some((tab) => tab.path === path)) return;
    setBusy("load:" + path);
    try {
      const file = await readRaw(workspace.id, { path });
      setTabs((current) => openTab(current, { path, saved: file.content || "", text: file.content || "", hash: file.hash, binary: Boolean(file.binary), missing: file.exists === false }));
    } catch (error) {
      toast(t("aiWorkspace.loadFailed"), errorMessage(error, t));
      setActive((current) => (current === path ? "" : current));
    } finally {
      setBusy("");
    }
  }, [tabs, workspace.id, t, toast]);

  useEffect(() => {
    if (open && initialPath) void openFile(initialPath);
    if (open) setView(initialView);
    // Only when the window opens for a file.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initialPath, initialView]);

  const current = tabs.find((tab) => tab.path === active);

  const lspCall = useCallback(async (path: string, op: LSPOp, line?: number, column?: number, extra?: LSPExtra) => {
    const response = await v8Api.call<{ result: LSPStatus }>("POST", `${base(workspace.id)}/lsp`, { op, path, ...(line ? { line, column } : {}), ...(extra || {}) });
    return response.result;
  }, [workspace.id]);
  const activeLanguage = lspLanguage(active);
  const lspStatus = activeLanguage ? lspState[activeLanguage] : undefined;

  useEffect(() => {
    if (!open || !active || !activeLanguage) return;
    let cancelled = false;
    lspCall(active, "status").then((status) => { if (!cancelled) setLspState((state) => ({ ...state, [activeLanguage]: status })); }).catch(() => undefined);
    return () => { cancelled = true; };
  }, [open, active, activeLanguage, lspCall]);

  async function startLsp() {
    if (!current || !activeLanguage) return;
    setLspBusy(true);
    try {
      const status = await lspCall(current.path, "start");
      setLspState((state) => ({ ...state, [activeLanguage]: status }));
      if (status.available === false) toast(t("aiWorkspace.lspMissing"), status.install ? t("aiWorkspace.lspInstall", { command: status.install }) : status.reason);
    } catch (error) {
      toast(t("aiWorkspace.lspFailed"), errorMessage(error, t));
    } finally {
      setLspBusy(false);
    }
  }

  const currentPath = current?.path || "";
  const lspRunning = Boolean(lspStatus?.running);
  const editorLsp = useMemo<EditorLSP | null>(() => {
    if (!currentPath || !lspRunning) return null;
    const language = lspLanguage(currentPath);
    return {
      query: async (op, line, column, extra) => {
        const status = await lspCall(currentPath, op, line, column, extra);
        // The server stopped (idle): the button comes back.
        if (status && status.running === false) setLspState((state) => ({ ...state, [language]: status }));
        return status;
      },
      clean: () => {
        const tab = tabsRef.current.find((item) => item.path === currentPath);
        return Boolean(tab) && !isDirty(tab as EditorTab);
      },
      onDefinition: (place) => {
        if (!place) {
          toast(t("aiWorkspace.lspNoDefinition"));
          return;
        }
        const target = { ...place, seq: Date.now() };
        if (place.path === currentPath) setReveal(target);
        else void openFile(place.path).then(() => setReveal(target));
      },
    };
  }, [currentPath, lspRunning, lspCall, openFile, t, toast]);

  async function save(tab: EditorTab | undefined, overwrite = false) {
    if (!tab || tab.binary || (!isDirty(tab) && !overwrite)) return;
    setBusy("save:" + tab.path);
    try {
      const response = await v8Api.call<{ file: { hash: string } }>("PUT", `${base(workspace.id)}/file`, { path: tab.path, content: tab.text, expectedHash: overwrite ? "" : tab.hash });
      setTabs((list) => updateTab(list, tab.path, { saved: tab.text, hash: response.file.hash, missing: false }));
      setRevision((value) => value + 1);
      setConflict((value) => (value === tab.path ? "" : value));
      setPreviewKey((value) => value + 1);
      toast(t("aiWorkspace.saved", { path: tab.path }));
    } catch (error) {
      const status = (error as { status?: number })?.status;
      if (status === 409 || /changed since it was opened|被改动过/.test(String((error as Error)?.message || ""))) setConflict(tab.path);
      else toast(t("aiWorkspace.saveFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  async function reload(tab: EditorTab) {
    try {
      const file = await readRaw(workspace.id, { path: tab.path });
      setTabs((list) => updateTab(list, tab.path, { saved: file.content || "", text: file.content || "", hash: file.hash, binary: Boolean(file.binary), missing: file.exists === false }));
      setConflict("");
    } catch (error) {
      toast(t("aiWorkspace.loadFailed"), errorMessage(error, t));
    }
  }

  async function close(path: string) {
    const tab = tabs.find((item) => item.path === path);
    if (tab && isDirty(tab) && !(await confirm(t("aiWorkspace.closeDirty", { path }), { confirmLabel: t("aiWorkspace.discard"), destructive: true }))) return;
    const next = closeTab(tabs, path, active);
    setTabs(next.tabs);
    setActive(next.active);
  }

  async function requestClose(next: boolean) {
    if (next) return onOpenChange(true);
    const dirty = tabs.filter(isDirty).length;
    if (dirty > 0 && !(await confirm(t("aiWorkspace.closeWindowDirty", { n: dirty }), { confirmLabel: t("aiWorkspace.discard"), destructive: true }))) return;
    onOpenChange(false);
  }

  const [previewKey, setPreviewKey] = useState(0);

  return (
    <Dialog open={open} onOpenChange={(next) => void requestClose(next)}>
      <DialogContent className="h-[calc(var(--panel-viewport-height,100dvh)-3rem)] w-[min(1400px,calc(100%-1.5rem))] max-w-none gap-0 overflow-hidden p-0 sm:p-0 [&>button.absolute]:hidden" aria-describedby={undefined} data-testid="workspace-window">
        {confirmDialog}
        <header className="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-2">
          <DialogPrimitive.Title className="min-w-0 flex-1 truncate text-sm font-semibold" title={workspace.root}>
            {t("aiWorkspace.title")} · {name} <span className="font-normal text-muted-foreground">{workspace.root}</span>
          </DialogPrimitive.Title>
          <Segmented<WorkspaceView> size="sm" label={t("aiWorkspace.title")} value={view} onValueChange={setView} options={[{ value: "code", label: t("aiWorkspace.code") }, { value: "diff", label: t("aiWorkspace.diff") }, { value: "preview", label: t("aiWorkspace.preview") }]} />
          <Button size="sm" variant="outline" className="h-7" title={t("aiWorkspace.deployHint")} onClick={() => { onAskAI(t("aiWorkspace.deployText")); void requestClose(false); }}><Rocket className="h-3.5 w-3.5" />{t("aiWorkspace.deploy")}</Button>
          <DialogPrimitive.Close className="rounded-md p-1.5 text-muted-foreground hover:bg-accent hover:text-foreground" aria-label="Close"><X className="h-4 w-4" /></DialogPrimitive.Close>
        </header>
        <div className="relative flex min-h-0 flex-1">
          {view !== "preview" && (
            <aside className={cn("flex w-60 shrink-0 flex-col border-r bg-card", treeOpen ? "max-md:absolute max-md:inset-y-0 max-md:left-0 max-md:z-10 max-md:w-[80%] max-md:shadow-lg" : "max-md:hidden")}>
              <p className="px-3 pb-1 pt-2 text-micro font-medium uppercase tracking-wide text-muted-foreground">{t("aiWorkspace.files")}</p>
              <div className="min-h-0 flex-1 overflow-y-auto px-1 pb-3 text-xs">
                <TreeLevel workspaceId={workspace.id} dir="" depth={0} active={active} marks={marks} onOpen={(path) => { setTreeOpen(false); void openFile(path); }} />
              </div>
            </aside>
          )}
          <section className="flex min-w-0 flex-1 flex-col">
            {view === "preview" ? (
              <PreviewPane workspaceId={workspace.id} reloadKey={previewKey} onAskAI={(text) => { onAskAI(text); void requestClose(false); }} />
            ) : (
              <>
                <div className="flex shrink-0 items-center gap-0.5 overflow-x-auto border-b px-1" role="tablist">
                  <PlainButton type="button" className="shrink-0 rounded p-1.5 text-muted-foreground hover:bg-muted md:hidden" aria-label={t("aiWorkspace.files")} aria-expanded={treeOpen} onClick={() => setTreeOpen((value) => !value)}><FolderTree className="h-4 w-4" /></PlainButton>
                  {tabs.map((tab) => (
                    <div key={tab.path} role="tab" aria-selected={tab.path === active} className={cn("group flex shrink-0 items-center gap-1 rounded-t-md px-2 py-1.5 text-xs", tab.path === active ? "bg-muted font-medium" : "text-muted-foreground hover:bg-muted/60")}>
                      <PlainButton type="button" className="max-w-[14rem] truncate font-mono md:min-h-0 md:min-w-0" title={tab.path} onClick={() => setActive(tab.path)}>{tab.path.split("/").pop()}</PlainButton>
                      {isDirty(tab) ? <Circle className="h-2 w-2 fill-current text-warning" aria-label={t("aiWorkspace.unsaved")} /> : null}
                      <PlainButton type="button" className="rounded p-0.5 opacity-60 hover:bg-background hover:opacity-100 md:min-h-0 md:min-w-0" aria-label={t("aiWorkspace.closeTab", { path: tab.path })} onClick={() => void close(tab.path)}><X className="h-3 w-3" /></PlainButton>
                    </div>
                  ))}
                  {current && view === "code" && !current.binary && activeLanguage && (
                    lspStatus?.running ? (
                      <span className="ml-auto flex shrink-0 items-center gap-1.5 px-2 text-micro text-muted-foreground" title={t("aiWorkspace.lspOn", { server: lspStatus.server || "" })} data-testid="lsp-on"><span className="h-1.5 w-1.5 rounded-full bg-success" />{lspStatus.server}</span>
                    ) : (
                      <Button size="sm" variant="ghost" className="ml-auto h-7 shrink-0" loading={lspBusy} title={lspStatus?.available === false && lspStatus.install ? `${t("aiWorkspace.lspMissing")} · ${t("aiWorkspace.lspInstall", { command: lspStatus.install })}` : t("aiWorkspace.lspStartHint")} onClick={() => void startLsp()} data-testid="lsp-start"><Sparkles className="h-3.5 w-3.5" />{t("aiWorkspace.lspStart")}</Button>
                    )
                  )}
                  {current && view === "code" && !current.binary && (
                    <Button size="sm" variant="ghost" className={cn("h-7 shrink-0", !activeLanguage && "ml-auto")} disabled={!isDirty(current) || Boolean(busy)} loading={busy === "save:" + current.path} onClick={() => void save(current)} title="Ctrl+S"><Save className="h-3.5 w-3.5" />{t("aiWorkspace.save")}</Button>
                  )}
                </div>
                {current && conflict === current.path && (
                  <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-warning/40 bg-warning/10 px-3 py-2 text-xs" role="alert">
                    <span className="flex-1">{t("aiWorkspace.conflict")} {isDirty(current) ? t("aiWorkspace.reloadLoses") : ""}</span>
                    <Button size="sm" variant="outline" className="h-7" onClick={() => void reload(current)}>{t("aiWorkspace.reload")}</Button>
                    <Button size="sm" variant="outline" className="h-7" onClick={() => void save(current, true)}>{t("aiWorkspace.overwrite")}</Button>
                  </div>
                )}
                <div className="min-h-0 flex-1">
                  {busy === "load:" + active ? (
                    <p className="flex items-center gap-2 p-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("aiWorkspace.loading")}</p>
                  ) : !current ? (
                    <p className="p-6 text-sm text-muted-foreground">{t("aiWorkspace.noFile")}</p>
                  ) : current.binary ? (
                    <p className="p-6 text-sm text-muted-foreground">{t("aiWorkspace.binary")}</p>
                  ) : view === "diff" ? (
                    <FileDiff workspaceId={workspace.id} tab={current} change={marks.get(current.path)} />
                  ) : (
                    <CodeEditor path={current.path} value={current.text} onChange={(text) => setTabs((list) => updateTab(list, current.path, { text }))} onSave={() => void save(tabs.find((tab) => tab.path === current.path))} lsp={editorLsp} revision={revision} reveal={reveal?.path === current.path ? reveal : undefined} />
                  )}
                </div>
              </>
            )}
          </section>
        </div>
      </DialogContent>
    </Dialog>
  );
}

const KIND_TONE: Record<string, string> = { A: "text-success", M: "text-warning", D: "text-destructive", R: "text-primary" };

function TreeLevel({ workspaceId, dir, depth, active, marks, onOpen }: { workspaceId: string; dir: string; depth: number; active: string; marks: Map<string, PanelFile>; onOpen: (path: string) => void }) {
  const { t } = useI18n();
  const [entries, setEntries] = useState<TreeEntry[] | null>(null);
  const [failed, setFailed] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  useEffect(() => {
    let cancelled = false;
    v8Api
      .call<{ tree: { tree?: string } }>("GET", `${base(workspaceId)}/tree?${new URLSearchParams({ path: dir || ".", depth: "1" }).toString()}`)
      .then((response) => { if (!cancelled) setEntries(parseTree(response.tree?.tree || "", dir)); })
      .catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; };
  }, [workspaceId, dir]);
  const pad = { paddingLeft: `${depth * 12 + 6}px` };
  if (failed) return <p className="py-1 text-destructive" style={pad}>{t("aiWorkspace.loadFailed")}</p>;
  if (!entries) return <p className="flex items-center gap-1 py-1 text-muted-foreground" style={pad}><Loader2 className="h-3 w-3 animate-spin" />{t("aiWorkspace.loading")}</p>;
  if (entries.length === 0 && depth > 0) return <p className="py-1 text-muted-foreground" style={pad}>{t("aiWorkspace.emptyDir")}</p>;
  return (
    <ul role={depth === 0 ? "tree" : "group"}>
      {entries.map((entry) => {
        const mark = marks.get(entry.path);
        const open = Boolean(expanded[entry.path]);
        return (
          <li key={entry.path} role="treeitem" aria-expanded={entry.dir ? open : undefined}>
            <PlainButton type="button" style={pad} className={cn("flex w-full items-center gap-1 rounded px-1 py-0.5 text-left hover:bg-muted md:min-h-0", active === entry.path && "bg-muted font-medium")} onClick={() => (entry.dir ? setExpanded((value) => ({ ...value, [entry.path]: !open })) : onOpen(entry.path))} title={entry.path}>
              {entry.dir ? (open ? <ChevronDown className="h-3 w-3 shrink-0" /> : <ChevronRight className="h-3 w-3 shrink-0" />) : <span className="w-3 shrink-0" />}
              {entry.dir ? <Folder className="h-3.5 w-3.5 shrink-0 text-primary/70" /> : <File className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />}
              <span className="min-w-0 flex-1 truncate">{entry.name}</span>
              {mark && <span className={cn("shrink-0 font-mono text-micro font-semibold", KIND_TONE[mark.kind])} title={mark.kind === "A" ? t("aiWorkspace.added") : t("aiWorkspace.changed")}>{mark.kind}</span>}
            </PlainButton>
            {entry.dir && open && <TreeLevel workspaceId={workspaceId} dir={entry.path} depth={depth + 1} active={active} marks={marks} onOpen={onOpen} />}
          </li>
        );
      })}
    </ul>
  );
}

function FileDiff({ workspaceId, tab, change }: { workspaceId: string; tab: EditorTab; change?: PanelFile }) {
  const { t } = useI18n();
  const [before, setBefore] = useState<string | null>(null);
  const [failed, setFailed] = useState(false);
  const first = change?.changeIds[0];
  useEffect(() => {
    setBefore(null);
    setFailed(false);
    if (!first) return;
    let cancelled = false;
    readRaw(workspaceId, { path: tab.path, changeId: first })
      .then((file) => { if (!cancelled) setBefore(file.content || ""); })
      .catch(() => { if (!cancelled) setFailed(true); });
    return () => { cancelled = true; };
  }, [workspaceId, tab.path, first]);
  const [narrow, setNarrow] = useState(() => typeof window !== "undefined" && window.innerWidth < 900);
  useEffect(() => {
    const onResize = () => setNarrow(window.innerWidth < 900);
    window.addEventListener("resize", onResize);
    return () => window.removeEventListener("resize", onResize);
  }, []);
  if (!change) return <p className="p-6 text-sm text-muted-foreground">{t("aiWorkspace.diffNone")}</p>;
  if (failed) return <p className="p-6 text-sm text-destructive">{t("aiWorkspace.loadFailed")}</p>;
  if (before === null) return <p className="flex items-center gap-2 p-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("aiWorkspace.loading")}</p>;
  return (
    <div className="flex h-full flex-col">
      <p className="flex shrink-0 gap-4 border-b px-3 py-1 text-micro text-muted-foreground">
        {change.kind === "A" ? t("aiWorkspace.diffNew") : narrow ? t("aiWorkspace.diffTitle") : <><span className="flex-1">{t("aiWorkspace.diffBefore")}</span>{!narrow && <span className="flex-1">{t("aiWorkspace.diffAfter")}</span>}</>}
      </p>
      <div className="min-h-0 flex-1"><DiffView path={tab.path} before={before} after={tab.text} unified={narrow} /></div>
    </div>
  );
}

function PreviewPane({ workspaceId, reloadKey, onAskAI }: { workspaceId: string; reloadKey: number; onAskAI: (text: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [previews, setPreviews] = useState<Preview[] | null>(null);
  const [frameKey, setFrameKey] = useState(0);
  const [building, setBuilding] = useState(false);
  const [build, setBuild] = useState<{ ok: boolean; code: number; seconds: number; error: string } | null>(null);
  const load = useCallback((signal?: AbortSignal) => {
    v8Api.call<{ previews: Preview[] }>("GET", `${base(workspaceId)}/previews`, undefined, signal ? { signal } : undefined)
      .then((response) => { if (!signal?.aborted) setPreviews(response.previews || []); })
      .catch(() => { if (!signal?.aborted) setPreviews([]); });
  }, [workspaceId]);
  useEffect(() => {
    const controller = new AbortController();
    load(controller.signal);
    return () => controller.abort();
  }, [load]);
  // A save shows in the preview.
  useEffect(() => { if (reloadKey > 0) setFrameKey((value) => value + 1); }, [reloadKey]);
  const preview = previews?.[0];

  async function rebuild() {
    setBuilding(true);
    setBuild(null);
    try {
      const response = await v8Api.call<{ result: { exitCode?: number; seconds?: number; firstError?: string; output?: string } }>("POST", `${base(workspaceId)}/build`);
      const code = Number(response.result?.exitCode ?? -1);
      setBuild({ ok: code === 0, code, seconds: Number(response.result?.seconds || 0), error: String(response.result?.firstError || response.result?.output || "").slice(-3000) });
      if (code === 0) setFrameKey((value) => value + 1);
    } catch (error) {
      toast(t("aiWorkspace.buildFailed", { code: "?" }), errorMessage(error, t));
    } finally {
      setBuilding(false);
    }
  }

  async function stop() {
    if (!preview) return;
    try {
      await v8Api.call("DELETE", `${base(workspaceId)}/previews/${encodeURIComponent(preview.token)}`);
      toast(t("aiWorkspace.stopped"));
    } catch (error) {
      toast(t("aiWorkspace.stop"), errorMessage(error, t));
    }
    load();
  }

  if (previews === null) return <p className="flex items-center gap-2 p-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("aiWorkspace.loading")}</p>;
  const href = preview ? previewHref(preview.url, window.location.origin) : "";
  return (
    <div className="flex h-full flex-col">
      <div className="flex shrink-0 flex-wrap items-center gap-1.5 border-b px-3 py-1.5 text-xs">
        {preview ? (
          <>
            <span className="mr-1 font-medium">{preview.kind === "dev" ? t("aiWorkspace.previewDev", { port: preview.port || "" }) : t("aiWorkspace.previewStatic")}</span>
            <Button size="sm" variant="ghost" className="h-7" onClick={() => setFrameKey((value) => value + 1)}><RefreshCw className="h-3.5 w-3.5" />{t("aiWorkspace.refresh")}</Button>
            <a href={href} target="_blank" rel="noopener noreferrer" className="inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-xs font-medium hover:bg-accent"><ExternalLink className="h-3.5 w-3.5" />{t("aiWorkspace.newTab")}</a>
            <Button size="sm" variant="ghost" className="h-7" onClick={() => void stop()}><Square className="h-3.5 w-3.5" />{t("aiWorkspace.stop")}</Button>
          </>
        ) : null}
        <Button size="sm" variant="outline" className="ml-auto h-7" loading={building} onClick={() => void rebuild()}><Hammer className="h-3.5 w-3.5" />{building ? t("aiWorkspace.rebuilding") : t("aiWorkspace.rebuild")}</Button>
      </div>
      {build && (
        <div className={cn("shrink-0 border-b px-3 py-2 text-xs", build.ok ? "bg-success/10" : "bg-destructive/10")} role="status">
          {build.ok ? t("aiWorkspace.buildDone", { seconds: build.seconds }) : (
            <div className="flex flex-col gap-1.5">
              <div className="flex items-center gap-2"><span className="flex-1 font-medium">{t("aiWorkspace.buildFailed", { code: build.code })}</span><Button size="sm" variant="outline" className="h-7" onClick={() => onAskAI(t("aiWorkspace.askFixText", { code: build.code, error: build.error }))}><Wand2 className="h-3.5 w-3.5" />{t("aiWorkspace.askFix")}</Button></div>
              {build.error && <pre className="max-h-32 overflow-auto whitespace-pre-wrap font-mono text-micro text-foreground/80">{build.error}</pre>}
            </div>
          )}
        </div>
      )}
      {preview ? (
        <>
          <iframe key={`${preview.token}:${frameKey}`} src={preview.url} title={t("aiWorkspace.preview")} sandbox="allow-scripts allow-forms allow-modals allow-popups allow-downloads" className="min-h-0 w-full flex-1 bg-white" data-testid="workspace-preview" />
          <p className="shrink-0 border-t px-3 py-1 text-micro text-muted-foreground">{t("aiWorkspace.previewNote")}</p>
        </>
      ) : (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-sm text-muted-foreground">
          <p>{t("aiWorkspace.noPreview")}</p>
          <Button size="sm" variant="outline" onClick={() => onAskAI(t("aiWorkspace.askPreviewText"))}><Wand2 className="h-3.5 w-3.5" />{t("aiWorkspace.askPreview")}</Button>
        </div>
      )}
    </div>
  );
}
