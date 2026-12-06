// The code editor's workbench: the project's files, search, configuration
// and the assistant down the side; tabs and the editor in the middle; runs
// and terminals below. The assistant's changes are watched: open files it
// changed reload by themselves (unless they have unsaved edits), and the
// files it touched are marked in the tree. A code block in its replies can
// go straight into the open file at the cursor. With a language service
// running: completion, formatting (also on save), references, rename, the
// outline and the project's problems; a second pane shows another file
// side by side.
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EditorView } from "@codemirror/view";
import { AlertTriangle, Bot, Bug, Circle, Columns2, GitBranch, FileSearch, Files, ListTree, Loader2, Pencil, Play, Plus, RefreshCw, Repeat, Save, Search, Settings2, Sparkles, SquareTerminal, Wand2, X, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { CodeEditor, DiffView, type EditorCursor } from "@/components/ai-workspace/code-editor";
import { wordAt, type EditorLSP } from "@/components/ai-workspace/editor-lsp";
import type { InlineFetcher } from "@/components/ai-workspace/inline-suggest";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { useWorkbenchFocused, useWorkbenchVisible } from "@/layouts/workbench-context";
import { lspLanguage, problemCounts, type LSPExtra, type LSPOp, type LSPProblem, type LSPStatus } from "@/lib/ai-lsp";
import { closeTab, isDirty, languageName, languageOf, openTab, updateTab, type EditorTab, type TreeEntry } from "@/lib/ai-workspace";
import { copyText } from "@/lib/clipboard";
import { registerEditorTarget } from "@/lib/ide-target";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { configFiles, DEFAULT_PREFS, folderLabel, ideBase, joinPath, loadPrefs, movedPath, newAIChanges, parseChanges, parseFileList, parseSettings, savePrefs, underPath, validName, type EditorPrefs, type IDEChange, type IDERun, type IDESettings, type IDEWorkspace } from "@/lib/ide";
import { gitMarks, parseGitStatus, type GitStatus } from "@/lib/ide-git";
import { cn } from "@/lib/utils";
import { IDEAIPanel } from "@/pages/ide/ide-ai-panel";
import { GitDiff, IDEGit, gitCall } from "@/pages/ide/ide-git";
import { IDEOutline } from "@/pages/ide/ide-outline";
import { IDEProblems, IDEReferences, type ReferenceList } from "@/pages/ide/ide-problems";
import { usePromptText } from "@/pages/ide/ide-prompt";
import { QuickOpen } from "@/pages/ide/ide-quick-open";
import { IDESearch } from "@/pages/ide/ide-search";
import { IDESettingsPanel } from "@/pages/ide/ide-settings-panel";
import { IDETerminals, useIDETerminals } from "@/pages/ide/ide-terminals";
import { FileTree, type TreeActions } from "@/pages/ide/ide-tree";
import { IDEDebugConsole, IDEDebugPanel, useIDEDebug } from "@/pages/ide/ide-debug";
import { debugLanguageOf, defaultProgram } from "@/lib/ide-debug";

type Side = "files" | "search" | "git" | "outline" | "debug" | "settings" | "ai";
type PanelMode = "terminal" | "problems" | "references" | "debug";
type RawFile = { path: string; content: string; hash: string; binary?: boolean; exists?: boolean };

const CHANGES_EVERY = 4_000;
const PROBLEMS_EVERY = 10_000;
const GIT_EVERY = 15_000;

export function IDEWorkbench({ workspace, place, onSwitch, onForget }: { workspace: IDEWorkspace; place: string; onSwitch: () => void; onForget?: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [askText, promptDialog] = usePromptText();
  const visible = useWorkbenchVisible();
  const focused = useWorkbenchFocused();
  const base = ideBase(workspace.id);
  const name = folderLabel(workspace.root);

  const [tabs, setTabs] = useState<EditorTab[]>([]);
  const [active, setActive] = useState("");
  const [loading, setLoading] = useState("");
  const [saving, setSaving] = useState("");
  const [conflict, setConflict] = useState("");
  const [side, setSide] = useState<Side | null>("files");
  const [treeVersion, setTreeVersion] = useState(0);
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set());
  const [prefs, setPrefsState] = useState<EditorPrefs>(() => (typeof window === "undefined" ? DEFAULT_PREFS : loadPrefs()));
  const [cursor, setCursor] = useState<EditorCursor | null>(null);
  const [reveal, setReveal] = useState<{ path: string; line: number; column: number; seq: number }>();
  const [revision, setRevision] = useState(0);
  const tabsRef = useRef(tabs);
  tabsRef.current = tabs;
  const viewRef = useRef<EditorView | null>(null);

  // Settings: runs, environment and what the project suggests.
  const [settings, setSettings] = useState<IDESettings>({ runs: [], env: [] });
  const [suggested, setSuggested] = useState<IDERun[]>([]);
  const [runName, setRunName] = useState("");
  useEffect(() => {
    let cancelled = false;
    v8Api.call<{ settings?: unknown; suggested?: unknown }>("GET", `${base}/settings`).then((response) => {
      if (cancelled) return;
      setSettings(parseSettings(response.settings));
      setSuggested(parseSettings({ runs: response.suggested }).runs);
    }).catch(() => undefined);
    return () => { cancelled = true; };
  }, [base]);
  const runs = settings.runs.length > 0 ? settings.runs : suggested;
  const run = runs.find((item) => item.name === runName) || runs[0];

  // Every file, for quick open and the configuration files.
  const [files, setFiles] = useState<string[] | null>(null);
  const [filesTruncated, setFilesTruncated] = useState(false);
  const [filesVersion, setFilesVersion] = useState(-1);
  const [quickOpenShown, setQuickOpenShown] = useState(false);
  const wantFiles = quickOpenShown || side === "settings";
  useEffect(() => {
    if (!wantFiles || filesVersion === treeVersion) return;
    let cancelled = false;
    v8Api.call<{ tree?: { tree?: string; truncated?: boolean } }>("GET", `${base}/tree?${new URLSearchParams({ path: ".", depth: "8" }).toString()}`).then((response) => {
      if (cancelled) return;
      setFiles(parseFileList(response.tree?.tree || "").filter((path) => !path.split("/").includes(".git")));
      setFilesTruncated(Boolean(response.tree?.truncated));
      setFilesVersion(treeVersion);
    }).catch(() => { if (!cancelled) setFiles([]); });
    return () => { cancelled = true; };
  }, [wantFiles, filesVersion, treeVersion, base]);

  const setPrefs = (next: EditorPrefs) => {
    setPrefsState(next);
    savePrefs(next);
  };

  const readFile = useCallback(async (path: string, changeId?: string) => {
    const response = await v8Api.call<{ file: RawFile }>("GET", `${base}/file?${new URLSearchParams({ path, ...(changeId ? { changeId } : {}) }).toString()}`);
    return response.file;
  }, [base]);

  const openFile = useCallback(async (path: string, line?: number) => {
    setActive(path);
    if (line) setReveal({ path, line, column: 1, seq: Date.now() });
    if (tabsRef.current.some((tab) => tab.path === path)) return;
    setLoading(path);
    try {
      const file = await readFile(path);
      setTabs((current) => openTab(current, { path, saved: file.content || "", text: file.content || "", hash: file.hash, binary: Boolean(file.binary), missing: file.exists === false }));
    } catch (error) {
      toast(t("ide.loadFailed"), errorMessage(error, t));
      setActive((current) => (current === path ? tabsRef.current[tabsRef.current.length - 1]?.path || "" : current));
    } finally {
      setLoading((current) => (current === path ? "" : current));
    }
  }, [readFile, t, toast]);

  const current = tabs.find((tab) => tab.path === active);

  // The assistant's changes: watched while the page shows.
  const [changes, setChanges] = useState<IDEChange[]>([]);
  const seen = useRef<Set<string> | null>(null);
  const reloadTabs = useCallback(async (paths: string[], moves: IDEChange[]) => {
    for (const move of moves) {
      if (!move.toPath) continue;
      const to = move.toPath;
      setTabs((list) => list.map((tab) => ({ ...tab, path: movedPath(tab.path, move.path, to) })));
      setActive((value) => movedPath(value, move.path, to));
    }
    let reloaded = 0;
    for (const path of paths) {
      const tab = tabsRef.current.find((item) => item.path === path);
      if (!tab) continue;
      if (isDirty(tab)) {
        toast(t("ide.aiDirtySkip", { path }));
        continue;
      }
      try {
        const file = await readFile(path);
        setTabs((list) => updateTab(list, path, { saved: file.content || "", text: file.content || "", hash: file.hash, binary: Boolean(file.binary), missing: file.exists === false }));
        reloaded += 1;
      } catch {
        // It stays as it was; a save will show the conflict.
      }
    }
    return reloaded;
  }, [readFile, t, toast]);

  useEffect(() => {
    if (!visible) return;
    const controller = new AbortController();
    let timer = 0;
    async function poll() {
      if (document.visibilityState !== "hidden") {
        try {
          const list = parseChanges(await v8Api.call<unknown>("GET", `/api/v8/ai/workspaces/${encodeURIComponent(workspace.id)}/changes?limit=60`, undefined, { signal: controller.signal }));
          if (controller.signal.aborted) return;
          if (seen.current === null) {
            seen.current = new Set(list.map((item) => item.id));
          } else {
            const { fresh, paths } = newAIChanges(list, seen.current);
            list.forEach((item) => seen.current?.add(item.id));
            if (fresh.length > 0) {
              setTreeVersion((value) => value + 1);
              const reloaded = await reloadTabs(paths, fresh.filter((item) => item.kind === "move"));
              const files = new Set(fresh.map((item) => item.toPath || item.path)).size;
              toast(t("ide.aiChanged", { n: files }), reloaded > 0 ? t("ide.aiReloaded", { n: reloaded }) : undefined);
            }
          }
          setChanges(list.filter((item) => !item.runId.startsWith("you-") && !item.reverted));
        } catch {
          // Offline: keep what was shown.
        }
      }
      if (!controller.signal.aborted) timer = window.setTimeout(() => void poll(), CHANGES_EVERY);
    }
    void poll();
    return () => {
      controller.abort();
      window.clearTimeout(timer);
    };
  }, [visible, workspace.id, reloadTabs, t, toast]);
  const marks = useMemo(() => {
    const map = new Map<string, IDEChange>();
    for (const change of changes) if (!map.has(change.toPath || change.path)) map.set(change.toPath || change.path, change);
    return map;
  }, [changes]);

  // "Insert into the editor" from the assistant's code blocks.
  const insertable = Boolean(current && !current.binary && visible);
  const currentPath = current?.path || "";
  useEffect(() => {
    if (!insertable || !currentPath) return;
    return registerEditorTarget({
      id: `${workspace.id}:${currentPath}`,
      label: t("ide.insertTarget", { path: currentPath }),
      insert: (text) => {
        const view = viewRef.current;
        if (!view) return false;
        view.dispatch(view.state.replaceSelection(text));
        view.focus();
        return true;
      },
    });
  }, [insertable, currentPath, workspace.id, t]);

  // Language servers.
  const [lspState, setLspState] = useState<Record<string, LSPStatus>>({});
  const [lspBusy, setLspBusy] = useState(false);
  const lspCall = useCallback(async (path: string, op: LSPOp, line?: number, column?: number, extra?: LSPExtra) => {
    const response = await v8Api.call<{ result: LSPStatus }>("POST", `${base}/lsp`, { op, path, ...(line ? { line, column } : {}), ...(extra || {}) });
    return response.result;
  }, [base]);
  const activeLanguage = lspLanguage(currentPath);
  const lspStatus = activeLanguage ? lspState[activeLanguage] : undefined;
  useEffect(() => {
    if (!currentPath || !activeLanguage) return;
    let cancelled = false;
    lspCall(currentPath, "status").then((status) => { if (!cancelled) setLspState((state) => ({ ...state, [activeLanguage]: status })); }).catch(() => undefined);
    return () => { cancelled = true; };
  }, [currentPath, activeLanguage, lspCall]);
  async function startLsp() {
    if (!currentPath || !activeLanguage) return;
    setLspBusy(true);
    try {
      const status = await lspCall(currentPath, "start");
      setLspState((state) => ({ ...state, [activeLanguage]: status }));
      if (status.available === false) toast(t("ide.lspMissing"), status.install ? t("ide.lspInstall", { command: status.install }) : status.reason);
    } catch (error) {
      toast(t("ide.lspFailed"), errorMessage(error, t));
    } finally {
      setLspBusy(false);
    }
  }
  const lspRunning = Boolean(lspStatus?.running);
  const lspStateRef = useRef(lspState);
  lspStateRef.current = lspState;
  const runningFor = (path: string) => Boolean(lspStateRef.current[lspLanguage(path)]?.running);
  const dirtyPath = (path: string) => {
    const tab = tabsRef.current.find((item) => item.path === path);
    return Boolean(tab && isDirty(tab));
  };

  // The bottom panel: terminals, problems and references.
  const [panelOpen, setPanelOpen] = useState(false);
  const [panelMode, setPanelMode] = useState<PanelMode>("terminal");
  const showPanel = (mode: PanelMode) => {
    setPanelMode(mode);
    setPanelOpen(true);
  };

  /** The file formatted by its language service, or null (not running,
   * cannot format, or nothing changed). */
  const formatText = useCallback(async (path: string, text: string, quiet: boolean): Promise<string | null> => {
    if (!runningFor(path)) {
      if (!quiet) toast(t("ide.formatNoLsp"));
      return null;
    }
    try {
      const status = await lspCall(path, "format", 0, 0, { text, tabSize: prefs.tabSize, insertSpaces: true });
      if (status.formatUnsupported) {
        if (!quiet) toast(t("ide.formatUnsupported"));
        return null;
      }
      return status.changed && typeof status.formatted === "string" ? status.formatted : null;
    } catch (error) {
      if (!quiet) toast(t("ide.formatFailed"), errorMessage(error, t));
      return null;
    }
    // runningFor reads a ref.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lspCall, prefs.tabSize, t, toast]);
  async function formatTab(path: string) {
    const tab = tabsRef.current.find((item) => item.path === path);
    if (!tab || tab.binary) return;
    const formatted = await formatText(path, tab.text, false);
    if (formatted !== null) setTabs((list) => updateTab(list, path, { text: formatted }));
  }

  const [references, setReferences] = useState<ReferenceList | null>(null);
  async function findReferences(path: string, line: number, column: number, word: string) {
    if (dirtyPath(path)) return toast(t("ide.saveFirst"));
    showPanel("references");
    setReferences({ word, places: null });
    try {
      const status = await lspCall(path, "references", line, column);
      setReferences({ word, places: status.references || [], truncated: status.truncated });
    } catch (error) {
      setReferences({ word, places: [] });
      toast(t("ide.lspFailed"), errorMessage(error, t));
    }
  }

  async function renameSymbol(path: string, line: number, column: number, word: string) {
    if (dirtyPath(path)) return toast(t("ide.saveFirst"));
    const answer = (await askText(t("ide.renamePromptSymbol", { word }), word))?.trim();
    if (!answer || answer === word) return;
    try {
      const status = await lspCall(path, "rename", line, column, { newName: answer });
      const renamed = status.renamed || [];
      await reloadTabs(renamed.map((item) => item.path), []);
      setRevision((value) => value + 1);
      const places = renamed.reduce((sum, item) => sum + item.edits, 0);
      if (status.failed) toast(t("ide.renameFailed"), t("ide.renamePartial", { path: status.failed, files: renamed.length }));
      else toast(t("ide.renameDone", { files: renamed.length, n: places }));
    } catch (error) {
      toast(t("ide.renameFailed"), errorMessage(error, t));
    }
  }

  const makeLsp = useCallback((path: string): EditorLSP => {
    const language = lspLanguage(path);
    return {
      query: async (op, line, column, extra) => {
        const status = await lspCall(path, op, line, column, extra);
        if (status && status.running === false) setLspState((state) => ({ ...state, [language]: status }));
        return status;
      },
      clean: () => !dirtyPath(path),
      onDefinition: (target) => {
        if (!target) {
          toast(t("ide.lspNoDefinition"));
          return;
        }
        void openFile(target.path, target.line).then(() => setReveal({ ...target, seq: Date.now() }));
      },
      onReferences: (line, column) => {
        const view = viewRef.current;
        const word = view ? wordAt(view.state.doc, view.state.selection.main.head).text : "";
        void findReferences(path, line, column, word);
      },
      onRename: (line, column, word) => void renameSymbol(path, line, column, word),
      onFormat: () => void formatTab(path),
    };
    // The handlers read refs and the latest functions through closures made here.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [lspCall, openFile, t, toast, formatText]);
  const editorLsp = useMemo<EditorLSP | null>(() => (currentPath && lspRunning ? makeLsp(currentPath) : null), [currentPath, lspRunning, makeLsp]);

  // AI inline suggestions, when turned on in the settings.
  const inlineFor = useCallback((path: string): InlineFetcher => async (before, after, signal) => {
    const response = await v8Api.call<{ text?: string }>("POST", "/api/v8/ai/code/complete", { path, language: languageName(languageOf(path)), before, after }, { signal });
    return response.text || "";
  }, []);
  const inline = useMemo(() => (prefs.aiInline && currentPath ? inlineFor(currentPath) : null), [prefs.aiInline, currentPath, inlineFor]);

  // The second pane.
  const [splitPath, setSplitPath] = useState("");
  const splitTab = tabs.find((tab) => tab.path === splitPath && !tab.binary);
  const splitRunning = Boolean(splitTab && lspState[lspLanguage(splitTab.path)]?.running);
  const splitLsp = useMemo<EditorLSP | null>(() => (splitTab && splitRunning ? makeLsp(splitTab.path) : null), [splitTab?.path, splitRunning, makeLsp]); // eslint-disable-line react-hooks/exhaustive-deps
  const toggleSplit = () => setSplitPath((value) => (value ? "" : current && !current.binary ? current.path : ""));

  // The project's problems, from every running language service.
  const [problems, setProblems] = useState<LSPProblem[] | null>(null);
  const [problemsTruncated, setProblemsTruncated] = useState(false);
  const runningLanguages = Object.keys(lspState).filter((language) => lspState[language]?.running).sort().join(",");
  useEffect(() => {
    if (!visible || !runningLanguages) {
      setProblems(null);
      return;
    }
    let cancelled = false;
    let timer = 0;
    async function load() {
      if (document.visibilityState !== "hidden") {
        const languages = runningLanguages.split(",");
        const found: LSPProblem[] = [];
        let truncated = false;
        for (const language of languages) {
          const path = [currentPath, ...tabsRef.current.map((tab) => tab.path)].find((item) => item && lspLanguage(item) === language);
          if (!path) continue;
          try {
            const status = await lspCall(path, "problems");
            found.push(...(status.problems || []));
            truncated = truncated || Boolean(status.truncated);
          } catch {
            // Keep the others.
          }
        }
        if (cancelled) return;
        const rank = { error: 0, warning: 1, info: 2, hint: 3 } as const;
        setProblems(found.sort((a, b) => rank[a.severity] - rank[b.severity]));
        setProblemsTruncated(truncated);
      }
      if (!cancelled) timer = window.setTimeout(() => void load(), PROBLEMS_EVERY);
    }
    void load();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
    // currentPath is read when loading; a save (revision) loads again.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visible, runningLanguages, revision, lspCall]);
  const counts = problems ? problemCounts(problems) : null;
  const openAt = (path: string, line: number, column: number) => void openFile(path).then(() => setReveal({ path, line, column, seq: Date.now() }));

  // Debugging (Go and Python, on a host).
  const debug = useIDEDebug(workspace.id, (frame) => openAt(frame.path, frame.line, frame.column));
  const debugFrame = debug.stop?.frames.find((frame) => frame.id === debug.frameId) || null;
  const startDebug = () => {
    const language = debugLanguageOf(currentPath);
    const config = debug.config || (language ? { language, program: defaultProgram(currentPath, language), args: "" } : null);
    if (!config) {
      setSide("debug");
      return;
    }
    setSide("debug");
    showPanel("debug");
    void debug.start(config);
  };

  // Source control: the status is read while the page shows, and again
  // after a save or a change on disk.
  const [git, setGit] = useState<GitStatus | null>(null);
  const [gitLoading, setGitLoading] = useState(false);
  const [gitTick, setGitTick] = useState(0);
  const [gitDiffPath, setGitDiffPath] = useState("");
  useEffect(() => {
    if (!visible) return;
    let cancelled = false;
    let timer = 0;
    async function load() {
      if (document.visibilityState !== "hidden") {
        setGitLoading(true);
        try {
          const status = parseGitStatus(await gitCall(workspace.id, { op: "status" }));
          if (!cancelled) setGit(status);
        } catch {
          // Keep what was shown.
        } finally {
          if (!cancelled) setGitLoading(false);
        }
      }
      if (!cancelled) timer = window.setTimeout(() => void load(), GIT_EVERY);
    }
    void load();
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [visible, workspace.id, revision, treeVersion, gitTick]);
  const gitFileMarks = useMemo(() => gitMarks(git?.repo ? git.files : []), [git]);
  const gitChanged = (paths?: string[]) => {
    void reloadTabs(paths || tabsRef.current.map((tab) => tab.path), []).then(() => setRevision((value) => value + 1));
    setTreeVersion((value) => value + 1);
  };
  const currentText = useCallback(async (path: string) => {
    const tab = tabsRef.current.find((item) => item.path === path);
    if (tab && !tab.binary) return tab.text;
    return (await readFile(path)).content || "";
  }, [readFile]);

  // Saving.
  async function save(tab: EditorTab | undefined, overwrite = false) {
    if (!tab || tab.binary || (!isDirty(tab) && !overwrite && !tab.missing)) return;
    setSaving(tab.path);
    try {
      let content = tab.text;
      if (prefs.formatOnSave) {
        const formatted = await formatText(tab.path, content, true);
        if (formatted !== null) content = formatted;
      }
      const response = await v8Api.call<{ file: { hash: string } }>("PUT", `${base}/file`, { path: tab.path, content, expectedHash: overwrite ? "" : tab.hash });
      // Typing during the save stays; the formatted text replaces only what was saved.
      setTabs((list) => updateTab(list, tab.path, { ...(list.find((item) => item.path === tab.path)?.text === tab.text ? { text: content } : {}), saved: content, hash: response.file.hash, missing: false }));
      setRevision((value) => value + 1);
      setConflict((value) => (value === tab.path ? "" : value));
      if (tab.missing) setTreeVersion((value) => value + 1);
      toast(t("ide.saved", { path: tab.path }));
    } catch (error) {
      const status = (error as { status?: number })?.status;
      if (status === 409 || /changed since it was opened|被改动过/.test(String((error as Error)?.message || ""))) setConflict(tab.path);
      else toast(t("ide.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving("");
    }
  }

  async function reload(tab: EditorTab) {
    try {
      const file = await readFile(tab.path);
      setTabs((list) => updateTab(list, tab.path, { saved: file.content || "", text: file.content || "", hash: file.hash, binary: Boolean(file.binary), missing: file.exists === false }));
      setConflict("");
    } catch (error) {
      toast(t("ide.loadFailed"), errorMessage(error, t));
    }
  }

  async function close(path: string) {
    const tab = tabs.find((item) => item.path === path);
    if (tab && isDirty(tab) && !(await confirm(t("ide.closeDirty", { path }), { confirmLabel: t("ide.discard"), destructive: true }))) return;
    const next = closeTab(tabsRef.current, path, active);
    setTabs(next.tabs);
    setActive(next.active);
  }

  const dirtyCount = tabs.filter(isDirty).length;
  async function switchProject() {
    if (dirtyCount > 0 && !(await confirm(t("ide.leaveDirty", { n: dirtyCount }), { confirmLabel: t("ide.discard"), destructive: true }))) return;
    onSwitch();
  }
  useEffect(() => {
    if (dirtyCount === 0) return;
    const guard = (event: BeforeUnloadEvent) => { event.preventDefault(); event.returnValue = ""; };
    window.addEventListener("beforeunload", guard);
    return () => window.removeEventListener("beforeunload", guard);
  }, [dirtyCount]);

  // Terminals and runs.
  const [terminalTick, setTerminalTick] = useState(0);
  const [terminalId, setTerminalId] = useState("");
  const [starting, setStarting] = useState(false);
  const terminals = useIDETerminals(workspace.id, panelOpen && panelMode === "terminal" && visible, terminalTick);
  async function openTerminal(input: { cwd?: string; name?: string; command?: string }) {
    setStarting(true);
    try {
      const response = await v8Api.call<{ result?: { termId?: string } }>("POST", `${base}/terminals`, { cwd: input.cwd || "", name: input.name || "", command: input.command || "" });
      setTerminalId(String(response.result?.termId || ""));
      showPanel("terminal");
      setTerminalTick((value) => value + 1);
      if (input.command) toast(t("ide.runStarted", { name: input.name || input.command }));
    } catch (error) {
      toast(input.command ? t("ide.runFailed") : t("ide.terminalFailed"), errorMessage(error, t));
    } finally {
      setStarting(false);
    }
  }

  // File operations from the tree.
  const actions: TreeActions = {
    open: (path) => void openFile(path),
    newFile: async (dir) => {
      const answer = await askText(t("ide.newFilePrompt"));
      if (!answer) return;
      if (!validName(answer)) return toast(t("ide.badName"));
      const path = joinPath(dir, answer);
      try {
        await v8Api.call("POST", `${base}/fs`, { op: "create", path });
        if (dir) setExpanded((set) => new Set(set).add(dir));
        setTreeVersion((value) => value + 1);
        toast(t("ide.created", { path }));
        void openFile(path);
      } catch (error) {
        toast(t("ide.actionFailed"), errorMessage(error, t));
      }
    },
    newFolder: async (dir) => {
      const answer = await askText(t("ide.newFolderPrompt"));
      if (!answer) return;
      if (!validName(answer)) return toast(t("ide.badName"));
      const path = joinPath(dir, answer);
      try {
        await v8Api.call("POST", `${base}/fs`, { op: "mkdir", path });
        setExpanded((set) => { const next = new Set(set); if (dir) next.add(dir); next.add(path); return next; });
        setTreeVersion((value) => value + 1);
        toast(t("ide.created", { path }));
      } catch (error) {
        toast(t("ide.actionFailed"), errorMessage(error, t));
      }
    },
    rename: async (entry: TreeEntry) => {
      const answer = await askText(t("ide.renamePrompt"), entry.path);
      if (!answer || answer === entry.path) return;
      if (!validName(answer)) return toast(t("ide.badName"));
      const to = joinPath("", answer);
      const dirty = tabsRef.current.filter((tab) => underPath(tab.path, entry.path) && isDirty(tab));
      if (dirty.length > 0 && !(await confirm(t("ide.closeDirty", { path: dirty[0].path }), { confirmLabel: t("ide.discard"), destructive: true }))) return;
      try {
        await v8Api.call("POST", `${base}/fs`, { op: "move", path: entry.path, to });
        setTabs((list) => list.map((tab) => (underPath(tab.path, entry.path) ? { ...tab, path: movedPath(tab.path, entry.path, to), text: tab.saved } : tab)));
        setActive((value) => movedPath(value, entry.path, to));
        setTreeVersion((value) => value + 1);
        debug.moved(entry.path, to);
        toast(t("ide.moved", { path: to }));
      } catch (error) {
        toast(t("ide.actionFailed"), errorMessage(error, t));
      }
    },
    remove: async (entry: TreeEntry) => {
      if (!(await confirm(t(entry.dir ? "ide.deleteFolderConfirm" : "ide.deleteConfirm", { path: entry.path }), { confirmLabel: t("ide.delete"), destructive: true }))) return;
      try {
        await v8Api.call("POST", `${base}/fs`, { op: "delete", path: entry.path });
        const left = tabsRef.current.filter((tab) => !underPath(tab.path, entry.path));
        setTabs(left);
        setActive((value) => (underPath(value, entry.path) ? left[left.length - 1]?.path || "" : value));
        setTreeVersion((value) => value + 1);
        debug.moved(entry.path, null);
        toast(t("ide.deleted", { path: entry.path }));
      } catch (error) {
        toast(t("ide.actionFailed"), errorMessage(error, t));
      }
    },
    copyPath: (path) => {
      void copyText(`${workspace.root.replace(/[\\/]+$/, "")}/${path}`).then(() => toast(t("ide.copied")), () => undefined);
    },
    terminal: (dir) => void openTerminal({ cwd: dir }),
    // The client shows only what is inside a folder it was given.
    reveal: workspace.backend === "client" && isDesktop() ? (path) => desktopPost({ t: "aiReveal", path: `${workspace.root.replace(/[\\/]+$/, "")}/${path}` }) : undefined,
  };

  // Keys: Ctrl+P quick open, Ctrl+Shift+F search, Ctrl+` terminals.
  useEffect(() => {
    if (!visible || !focused) return;
    const onKey = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey)) return;
      const key = event.key.toLowerCase();
      if (key === "p" && !event.shiftKey) {
        event.preventDefault();
        setQuickOpenShown(true);
      } else if (key === "f" && event.shiftKey) {
        event.preventDefault();
        setSide("search");
      } else if (key === "`") {
        event.preventDefault();
        setPanelMode("terminal");
        setPanelOpen((value) => !value);
      } else if (key === "\\" && !event.shiftKey) {
        event.preventDefault();
        toggleSplit();
      } else if (key === "m" && event.shiftKey) {
        event.preventDefault();
        showPanel("problems");
      }
    };
    // Debugging: F5 start or continue, Shift+F5 stop, F10 step over, F11
    // step into (Shift: out), F9 a breakpoint on the cursor's line.
    const onDebugKey = (event: KeyboardEvent) => {
      if (event.ctrlKey || event.metaKey || event.altKey) return;
      const paused = debug.state === "stopped";
      if (event.key === "F5") {
        event.preventDefault();
        if (event.shiftKey) void debug.control("stop");
        else if (paused) void debug.control("continue");
        else if (!debug.active) startDebug();
      } else if (event.key === "F10" && paused) {
        event.preventDefault();
        void debug.control("next");
      } else if (event.key === "F11" && paused) {
        event.preventDefault();
        void debug.control(event.shiftKey ? "stepOut" : "stepIn");
      } else if (event.key === "F9" && currentPath && debugLanguageOf(currentPath) && cursor) {
        event.preventDefault();
        void debug.toggleBreakpoint(currentPath, cursor.line);
      }
    };
    window.addEventListener("keydown", onKey);
    window.addEventListener("keydown", onDebugKey);
    return () => {
      window.removeEventListener("keydown", onKey);
      window.removeEventListener("keydown", onDebugKey);
    };
    // toggleSplit reads the current tab; the debug keys read the session.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [visible, focused, current?.path, debug.state, debug.active, debug.config, cursor?.line, debug.points]);

  const [diff, setDiff] = useState<IDEChange | null>(null);
  const config = useMemo(() => (files ? configFiles(files) : null), [files]);

  const sideItems: Array<{ key: Side; label: string; icon: typeof Files }> = [
    { key: "files", label: t("ide.files"), icon: Files },
    { key: "search", label: t("ide.search"), icon: Search },
    { key: "git", label: t("ide.git"), icon: GitBranch },
    { key: "outline", label: t("ide.outline"), icon: ListTree },
    { key: "debug" as const, label: t("ide.debug"), icon: Bug },
    { key: "settings", label: t("ide.settings"), icon: Settings2 },
    { key: "ai", label: t("ide.ai"), icon: Bot },
  ];

  return (
    <div className="flex h-full min-h-0 flex-col overflow-hidden rounded-xl border bg-card" data-testid="ide-workbench">
      {confirmDialog}
      {promptDialog}
      <header className="flex shrink-0 flex-wrap items-center gap-2 border-b px-3 py-1.5">
        <div className="min-w-0 flex-1">
          <h1 className="truncate text-sm font-semibold" title={workspace.root}>{name}</h1>
          <p className="truncate font-mono text-micro text-muted-foreground" title={workspace.root}>{place} · {workspace.root}</p>
        </div>
        <div className="flex items-center gap-1">
          {runs.length > 0 ? (
            <Select value={run?.name || ""} onChange={(event) => setRunName(event.target.value)} className="h-7 w-40 text-xs" aria-label={t("ide.runPick")} title={run?.command}>
              {runs.map((item) => <option key={item.name} value={item.name}>{item.name}</option>)}
            </Select>
          ) : (
            <span className="hidden text-xs text-muted-foreground lg:inline">{t("ide.runNone")}</span>
          )}
          <Button size="sm" className="h-7" disabled={!run || starting} loading={starting} title={run?.command} onClick={() => run && void openTerminal({ cwd: run.cwd, name: run.name, command: run.command })} data-testid="ide-run"><Play className="h-3.5 w-3.5" />{t("ide.run")}</Button>
          <Button size="sm" variant="outline" className="h-7" disabled={debug.busy === "start"} title={`${t("ide.debugStart")} (F5)`} onClick={() => (debug.state === "stopped" ? void debug.control("continue") : debug.active ? setSide("debug") : startDebug())} data-testid="ide-debug-button"><Bug className="h-3.5 w-3.5" /><span className="max-sm:hidden">{debug.active ? t("ide.debugging") : t("ide.debugShort")}</span></Button>
          <Button size="sm" variant="outline" className="h-7" disabled={starting} onClick={() => void openTerminal({})}><SquareTerminal className="h-3.5 w-3.5" /><span className="max-sm:hidden">{t("ide.newTerminal")}</span></Button>
          <Button size="sm" variant="ghost" className="h-7" title={t("ide.quickOpen")} aria-label={t("ide.quickOpen")} onClick={() => setQuickOpenShown(true)}><FileSearch className="h-3.5 w-3.5" /></Button>
          <Button size="sm" variant="ghost" className="h-7" onClick={() => void switchProject()}><Repeat className="h-3.5 w-3.5" /><span className="max-sm:hidden">{t("ide.switchProject")}</span></Button>
        </div>
      </header>
      <div className="relative flex min-h-0 flex-1">
        <nav className="flex w-10 shrink-0 flex-col items-center gap-1 border-r bg-muted/30 py-2" aria-label={t("ide.files")}>
          {sideItems.map(({ key, label, icon: Icon }) => (
            <PlainButton key={key} type="button" aria-pressed={side === key} title={label} aria-label={label} className={cn("relative rounded-md p-2 text-muted-foreground hover:bg-muted hover:text-foreground md:min-h-0 md:min-w-0", side === key && "bg-background text-foreground shadow-sm")} onClick={() => setSide((value) => (value === key ? null : key))} data-testid={`ide-side-${key}`}>
              <Icon className="h-4 w-4" />
              {key === "ai" && changes.length > 0 && <span className="absolute right-1 top-1 h-1.5 w-1.5 rounded-full bg-primary" aria-hidden />}
              {key === "debug" && debug.active && <span className={cn("absolute right-1 top-1 h-1.5 w-1.5 rounded-full", debug.state === "stopped" ? "bg-warning" : "bg-success")} aria-hidden />}
              {key === "git" && git?.repo && git.files.length > 0 && <span className="absolute -right-0.5 top-0.5 min-w-[1rem] rounded-full bg-primary px-0.5 text-center text-micro leading-4 text-primary-foreground" aria-hidden>{git.files.length > 99 ? "99+" : git.files.length}</span>}
            </PlainButton>
          ))}
          <PlainButton type="button" aria-pressed={panelOpen} title={panelOpen ? t("ide.hidePanel") : t("ide.showPanel")} aria-label={panelOpen ? t("ide.hidePanel") : t("ide.showPanel")} className={cn("mt-auto rounded-md p-2 text-muted-foreground hover:bg-muted hover:text-foreground md:min-h-0 md:min-w-0", panelOpen && "text-foreground")} onClick={() => setPanelOpen((value) => !value)}><SquareTerminal className="h-4 w-4" /></PlainButton>
        </nav>
        {side && (
          <aside className="flex w-64 shrink-0 flex-col border-r max-md:absolute max-md:inset-y-0 max-md:left-10 max-md:z-10 max-md:w-[75%] max-md:bg-card max-md:shadow-lg lg:w-72">
            <div className="flex shrink-0 items-center gap-1 px-3 pb-1 pt-2">
              <p className="flex-1 text-micro font-medium uppercase tracking-wide text-muted-foreground">{sideItems.find((item) => item.key === side)?.label}</p>
              {side === "files" && (
                <>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.newFile")} title={t("ide.newFile")} onClick={() => void actions.newFile("")}><Plus className="h-3.5 w-3.5" /></PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.refresh")} title={t("ide.refresh")} onClick={() => setTreeVersion((value) => value + 1)}><RefreshCw className="h-3.5 w-3.5" /></PlainButton>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.collapse")} title={t("ide.collapse")} onClick={() => setExpanded(new Set())}><X className="h-3.5 w-3.5" /></PlainButton>
                </>
              )}
            </div>
            {side === "files" && <FileTree workspaceId={workspace.id} root={workspace.root} version={treeVersion} onSwitch={onSwitch} onForget={onForget} active={active} expanded={expanded} marks={marks} git={gitFileMarks} onToggle={(path) => setExpanded((set) => { const next = new Set(set); if (next.has(path)) next.delete(path); else next.add(path); return next; })} actions={actions} />}
            {side === "search" && <IDESearch workspaceId={workspace.id} onOpen={(path, line) => void openFile(path, line)} dirty={dirtyPath} onReplaced={(paths) => void reloadTabs(paths, []).then(() => setRevision((value) => value + 1))} />}
            {side === "git" && <IDEGit workspaceId={workspace.id} status={git} loading={gitLoading} unsaved={dirtyCount} onRefresh={() => setGitTick((value) => value + 1)} onOpen={(path) => void openFile(path)} onDiff={setGitDiffPath} onChanged={gitChanged} />}
            {side === "outline" && <IDEOutline path={current && !current.binary ? current.path : ""} running={lspRunning} version={revision} load={() => (currentPath ? lspCall(currentPath, "symbols") : Promise.resolve(null))} onJump={(line) => currentPath && setReveal({ path: currentPath, line, column: 1, seq: Date.now() })} />}
            {side === "debug" && <IDEDebugPanel debug={debug} currentPath={currentPath} dirty={dirtyCount} onOpen={openAt} onInstall={(command) => void openTerminal({ name: t("ide.debugInstallName"), command })} />}
            {side === "settings" && <IDESettingsPanel workspaceId={workspace.id} settings={settings} suggested={suggested} onSaved={setSettings} prefs={prefs} onPrefs={setPrefs} configFiles={config} onOpen={(path) => void openFile(path)} />}
            {side === "ai" && <IDEAIPanel workspace={workspace} path={current && !current.binary ? current.path : ""} cursor={cursor} changes={changes} onOpen={(path) => void openFile(path)} onDiff={setDiff} />}
          </aside>
        )}
        <section className="flex min-w-0 flex-1 flex-col">
          <div className="flex shrink-0 items-center gap-0.5 overflow-x-auto border-b px-1" data-testid="ide-tabs">
            {tabs.map((tab) => (
              <div key={tab.path} aria-current={tab.path === active ? "page" : undefined} className={cn("group flex shrink-0 items-center gap-1 rounded-t-md px-2 py-1.5 text-xs", tab.path === active ? "bg-muted font-medium" : "text-muted-foreground hover:bg-muted/60")}>
                <PlainButton type="button" className="max-w-[14rem] truncate font-mono md:min-h-0 md:min-w-0" title={tab.path} onClick={() => setActive(tab.path)}>{tab.path.split("/").pop()}</PlainButton>
                {marks.has(tab.path) && <Bot className="h-3 w-3 text-primary" aria-label={t("ide.aiMark")} />}
                {isDirty(tab) ? <Circle className="h-2 w-2 fill-current text-warning" aria-label={t("ide.unsaved")} /> : null}
                <PlainButton type="button" className="rounded p-0.5 opacity-60 hover:bg-background hover:opacity-100 md:min-h-0 md:min-w-0" aria-label={t("ide.closeTab", { path: tab.path })} onClick={() => void close(tab.path)}><X className="h-3 w-3" /></PlainButton>
              </div>
            ))}
            {current && !current.binary && activeLanguage && (
              lspStatus?.running ? (
                <span className="ml-auto flex shrink-0 items-center gap-1.5 px-2 text-micro text-muted-foreground" data-testid="lsp-on"><span className="h-1.5 w-1.5 rounded-full bg-success" />{lspStatus.server}</span>
              ) : (
                <Button size="sm" variant="ghost" className="ml-auto h-7 shrink-0" loading={lspBusy} title={lspStatus?.available === false && lspStatus.install ? `${t("ide.lspMissing")} · ${t("ide.lspInstall", { command: lspStatus.install })}` : t("ide.lspStartHint")} onClick={() => void startLsp()}><Sparkles className="h-3.5 w-3.5" />{t("ide.lspStart")}</Button>
              )
            )}
            {current && !current.binary && lspRunning && (
              <>
                <Button size="sm" variant="ghost" className="h-7 shrink-0 px-2" title={`${t("ide.format")} (Shift+Alt+F)`} aria-label={t("ide.format")} onClick={() => void formatTab(current.path)}><Wand2 className="h-3.5 w-3.5" /></Button>
                <Button size="sm" variant="ghost" className="h-7 shrink-0 px-2 max-sm:hidden" title={`${t("ide.references")} (Shift+F12)`} aria-label={t("ide.references")} onClick={() => editorLsp?.onReferences?.(cursor?.line || 1, cursor?.column || 1)}><Search className="h-3.5 w-3.5" /></Button>
                <Button size="sm" variant="ghost" className="h-7 shrink-0 px-2 max-sm:hidden" title={`${t("ide.renameSymbol")} (F2)`} aria-label={t("ide.renameSymbol")} onClick={() => {
                  const view = viewRef.current;
                  if (!view) return;
                  const word = wordAt(view.state.doc, view.state.selection.main.head);
                  void renameSymbol(current.path, cursor?.line || 1, cursor?.column || 1, word.text);
                }}><Pencil className="h-3.5 w-3.5" /></Button>
              </>
            )}
            {current && !current.binary && (
              <Button size="sm" variant="ghost" className="h-7 shrink-0 px-2 max-md:hidden" aria-pressed={Boolean(splitPath)} title={`${splitPath ? t("ide.splitClose") : t("ide.split")} (Ctrl+\\)`} aria-label={splitPath ? t("ide.splitClose") : t("ide.split")} onClick={toggleSplit}><Columns2 className="h-3.5 w-3.5" /></Button>
            )}
            {current && !current.binary && (
              <Button size="sm" variant="ghost" className={cn("h-7 shrink-0", !activeLanguage && "ml-auto")} disabled={(!isDirty(current) && !current.missing) || Boolean(saving)} loading={saving === current.path} onClick={() => void save(current)} title="Ctrl+S"><Save className="h-3.5 w-3.5" />{t("ide.save")}</Button>
            )}
          </div>
          {current && conflict === current.path && (
            <div className="flex shrink-0 flex-wrap items-center gap-2 border-b border-warning/40 bg-warning/10 px-3 py-2 text-xs" role="alert">
              <span className="flex-1">{t("ide.conflict")} {isDirty(current) ? t("ide.reloadLoses") : ""}</span>
              <Button size="sm" variant="outline" className="h-7" onClick={() => void reload(current)}>{t("ide.reload")}</Button>
              <Button size="sm" variant="outline" className="h-7" onClick={() => void save(current, true)}>{t("ide.overwrite")}</Button>
            </div>
          )}
          <div className={cn("flex min-h-0", panelOpen ? "flex-[3]" : "flex-1")}>
            <div className="min-h-0 min-w-0 flex-1">
            {loading && loading === active && !current ? (
              <p className="flex items-center gap-2 p-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("ide.loading")}</p>
            ) : !current ? (
              <div className="grid h-full place-items-center p-6 text-center text-sm text-muted-foreground">
                <div className="space-y-2">
                  <p>{t("ide.noFile")}</p>
                  <Button size="sm" variant="outline" onClick={() => setQuickOpenShown(true)}><FileSearch className="h-3.5 w-3.5" />{t("ide.quickOpen")}</Button>
                </div>
              </div>
            ) : current.binary ? (
              <p className="p-6 text-sm text-muted-foreground">{t("ide.binary")}</p>
            ) : (
              <CodeEditor
                path={current.path}
                value={current.text}
                onChange={(text) => setTabs((list) => updateTab(list, current.path, { text }))}
                onSave={() => void save(tabsRef.current.find((tab) => tab.path === current.path))}
                lsp={editorLsp}
                inline={inline}
                revision={revision}
                reveal={reveal?.path === current.path ? reveal : undefined}
                look={prefs}
                onView={(view) => { viewRef.current = view; }}
                onCursor={setCursor}
                breakpoints={debug.points[current.path]}
                debugLine={debugFrame && debugFrame.path === current.path ? debugFrame.line : null}
                onBreakpoint={debugLanguageOf(current.path) ? (line) => void debug.toggleBreakpoint(current.path, line) : undefined}
              />
            )}
            </div>
            {splitPath && (
              <div className="flex min-h-0 min-w-0 flex-1 flex-col border-l max-md:hidden" data-testid="ide-split">
                <div className="flex shrink-0 items-center gap-1 border-b px-1 py-0.5">
                  <Select value={splitTab?.path || ""} onChange={(event) => setSplitPath(event.target.value)} className="h-7 flex-1 text-xs" aria-label={t("ide.splitPick")}>
                    {!splitTab && <option value="">{t("ide.splitPick")}</option>}
                    {tabs.filter((tab) => !tab.binary).map((tab) => <option key={tab.path} value={tab.path}>{tab.path}</option>)}
                  </Select>
                  <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.splitClose")} title={t("ide.splitClose")} onClick={() => setSplitPath("")}><X className="h-3.5 w-3.5" /></PlainButton>
                </div>
                <div className="min-h-0 flex-1">
                  {splitTab ? (
                    <CodeEditor
                      path={splitTab.path}
                      value={splitTab.text}
                      onChange={(text) => setTabs((list) => updateTab(list, splitTab.path, { text }))}
                      onSave={() => void save(tabsRef.current.find((tab) => tab.path === splitTab.path))}
                      lsp={splitLsp}
                      breakpoints={debug.points[splitTab.path]}
                      debugLine={debugFrame && debugFrame.path === splitTab.path ? debugFrame.line : null}
                      onBreakpoint={debugLanguageOf(splitTab.path) ? (line) => void debug.toggleBreakpoint(splitTab.path, line) : undefined}
                      revision={revision}
                      reveal={reveal?.path === splitTab.path ? reveal : undefined}
                      look={prefs}
                    />
                  ) : <p className="p-4 text-xs text-muted-foreground">{t("ide.splitPick")}</p>}
                </div>
              </div>
            )}
          </div>
          {panelOpen && (
            <div className="flex min-h-[9rem] flex-[2] flex-col border-t">
              <div className="flex shrink-0 items-center gap-0.5 border-b px-1 text-xs">
                {([["terminal", t("ide.panelTerminal")], ["problems", counts ? `${t("ide.panelProblems")} ${counts.errors + counts.warnings || ""}`.trim() : t("ide.panelProblems")], ["references", t("ide.panelReferences")], ["debug", t("ide.panelDebug")]] as const).map(([mode, label]) => (
                  <PlainButton key={mode} type="button" aria-pressed={panelMode === mode} className={cn("rounded px-2 py-1 md:min-h-0", panelMode === mode ? "bg-muted font-medium text-foreground" : "text-muted-foreground hover:bg-muted/60")} onClick={() => setPanelMode(mode)} data-testid={`ide-panel-${mode}`}>{label}</PlainButton>
                ))}
                <PlainButton type="button" className="ml-auto rounded p-1 text-muted-foreground hover:bg-muted md:min-h-0 md:min-w-0" aria-label={t("ide.hidePanel")} title={t("ide.hidePanel")} onClick={() => setPanelOpen(false)}><X className="h-3.5 w-3.5" /></PlainButton>
              </div>
              <div className="min-h-0 flex-1">
                {panelMode === "terminal" && <IDETerminals workspaceId={workspace.id} terminals={terminals} current={terminalId} onPick={setTerminalId} onNew={() => void openTerminal({})} onHide={() => setPanelOpen(false)} onChanged={() => setTerminalTick((value) => value + 1)} />}
                {panelMode === "problems" && <IDEProblems problems={problems} running={Boolean(runningLanguages)} truncated={problemsTruncated} onOpen={openAt} />}
                {panelMode === "references" && <IDEReferences list={references} onOpen={openAt} />}
                {panelMode === "debug" && <IDEDebugConsole debug={debug} />}
              </div>
            </div>
          )}
          <footer className="flex shrink-0 items-center gap-3 border-t bg-muted/30 px-3 py-0.5 text-micro text-muted-foreground" data-testid="ide-status">
            {current && !current.binary ? (
              <>
                <span>{languageName(languageOf(current.path))}</span>
                {cursor && <span>{t("ide.statusLine", { line: cursor.line, column: cursor.column })}{cursor.selected > 0 ? ` ${t("ide.statusSelected", { n: cursor.selected })}` : ""}</span>}
                <span>{t("ide.spaces", { n: prefs.tabSize })}</span>
                <span>UTF-8</span>
              </>
            ) : <span>{name}</span>}
            {dirtyCount > 0 && <span className="text-warning">{t("ide.unsaved")} · {dirtyCount}</span>}
            {counts && (
              <PlainButton type="button" className="flex items-center gap-2 rounded px-1 hover:bg-muted md:min-h-0" title={t("ide.panelProblems")} onClick={() => showPanel("problems")} data-testid="ide-problem-count">
                <span className={cn("flex items-center gap-0.5", counts.errors > 0 && "text-destructive")}><XCircle className="h-3 w-3" />{counts.errors}</span>
                <span className={cn("flex items-center gap-0.5", counts.warnings > 0 && "text-warning")}><AlertTriangle className="h-3 w-3" />{counts.warnings}</span>
              </PlainButton>
            )}
            {git?.repo && (
              <PlainButton type="button" className="flex min-w-0 items-center gap-1 rounded px-1 hover:bg-muted md:min-h-0" title={t("ide.git")} onClick={() => setSide("git")} data-testid="ide-git-branch">
                <GitBranch className="h-3 w-3 shrink-0" /><span className="truncate">{git.branch || git.head}</span>
                {git.behind ? <span>↓{git.behind}</span> : null}
                {git.ahead ? <span>↑{git.ahead}</span> : null}
              </PlainButton>
            )}
            <span className="ml-auto truncate">{place}</span>
          </footer>
        </section>
      </div>
      <QuickOpen open={quickOpenShown} onOpenChange={setQuickOpenShown} files={files} truncated={filesTruncated} onPick={(path) => void openFile(path)} />
      <GitDiff workspaceId={workspace.id} path={gitDiffPath} current={currentText} onClose={() => setGitDiffPath("")} />
      <ChangeDiff change={diff} onClose={() => setDiff(null)} readFile={readFile} />
    </div>
  );
}

/** The file before the assistant's run changed it, against how it is now. */
function ChangeDiff({ change, onClose, readFile }: { change: IDEChange | null; onClose: () => void; readFile: (path: string, changeId?: string) => Promise<RawFile> }) {
  const { t } = useI18n();
  const [state, setState] = useState<{ before: string; after: string } | null>(null);
  const [failed, setFailed] = useState("");
  const [narrow, setNarrow] = useState(false);
  useEffect(() => {
    if (!change) return;
    let cancelled = false;
    setState(null);
    setFailed("");
    setNarrow(window.matchMedia?.("(max-width: 767px)").matches ?? false);
    Promise.all([readFile(change.path, change.id), change.kind === "delete" ? Promise.resolve<RawFile>({ path: change.path, content: "", hash: "" }) : readFile(change.path).catch(() => ({ path: change.path, content: "", hash: "" }))])
      .then(([before, after]) => { if (!cancelled) setState({ before: before.content || "", after: after.content || "" }); })
      .catch((error) => { if (!cancelled) setFailed(errorMessage(error, t)); });
    return () => { cancelled = true; };
  }, [change, readFile, t]);
  return (
    <Dialog open={Boolean(change)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <DialogContent className="flex h-[min(80vh,48rem)] w-[min(1200px,calc(100%-1.5rem))] max-w-none flex-col gap-2 p-3 sm:p-3" aria-describedby={undefined} data-testid="ide-diff">
        <DialogHeader><DialogTitle className="text-sm">{change ? t("ide.diffTitle", { path: change.path }) : ""}</DialogTitle></DialogHeader>
        <p className="flex gap-4 text-micro text-muted-foreground"><span>← {t("ide.diffBefore")}</span><span>{t("ide.diffNow")} →</span></p>
        <div className="min-h-0 flex-1 overflow-hidden rounded-md border">
          {failed ? <p className="p-4 text-sm text-destructive">{failed}</p> : !state || !change ? <p className="flex items-center gap-2 p-4 text-sm text-muted-foreground"><Loader2 className="h-4 w-4 animate-spin" />{t("ide.loading")}</p> : <DiffView path={change.path} before={state.before} after={state.after} unified={narrow} />}
        </div>
      </DialogContent>
    </Dialog>
  );
}
