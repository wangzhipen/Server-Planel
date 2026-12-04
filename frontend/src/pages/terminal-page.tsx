// The terminal page: tabs and splits of terminal sessions on one host.
import { PageBarActions } from "@/components/page-bar-actions";
import { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowUp, ClipboardCopy, ClipboardPaste, Download, Eraser, Loader2, Maximize2, Minus, Plus, Search, Settings2, TerminalSquare, Wifi, X, XCircle, Zap, Sparkles, Film, Layers, Columns2, Radio, ShieldAlert, FolderOpen } from "lucide-react";
import { BatchExecDialog, RecordingsDialog } from "@/pages/terminal-extras";
import { SnippetSidebar } from "@/pages/terminal-snippets";
import "@/i18n/pages/terminal-quick";

// Loaded when the AI sidebar is first opened (plan I8).
const TerminalAISidebar = lazy(() => import("@/pages/terminal/terminal-ai").then((module) => ({ default: module.TerminalAISidebar })));
import { isDesktop } from "@/lib/desktop";
import { queueFiles } from "@/lib/pending-files";
import { formatBytes } from "@/lib/formatters";
import { EMERGENCY_SSH_PREFIX, fetchEmergencyHosts, fetchLocalShells, isEmergencySsh, isLocalShell, localShellName, LOCAL_SHELL_PREFIX, type EmergencyHost, type LocalShell } from "@/lib/local-shell";
import { EmergencySshDialog } from "@/components/emergency-ssh-dialog";
import "@/i18n/pages/emergency-ssh";
import { TERMINAL_HANDOFF_EVENT, TERMINAL_HANDOFF_CANCEL_EVENT, handoffKey, newRelayId, saveLiveSessions, storeHandoff, takeHandoff, takeLiveSessions, type HandoffRequest } from "@/lib/terminal-handoff";
import { v8Api } from "@/api/v8";
import { hasCapability } from "@/api/capabilities";
import { useV8Query } from "@/hooks/use-v8-query";
import { useAppStore } from "@/stores/app-store";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useToast } from "@/components/ui/toast";
import { HostAvailabilityNotice } from "@/components/host-availability-notice";
import { hostAvailabilityMessage, resolveHostAvailability, readHostStatus } from "@/lib/host-availability";
import { useWorkbenchPath } from "@/layouts/workbench-context";
import { copyText } from "@/lib/clipboard";
import { peekTerminalRun, takeTerminalRun, terminalRunEvent } from "@/lib/terminal-run";
import { loadTerminalPrefs, terminalPrefsEvent, terminalThemes, type TerminalPrefs } from "@/lib/terminal-prefs";
import { resolveRemotePath, szFiles } from "@/lib/terminal-guard";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import "@xterm/xterm/css/xterm.css";
import { footerChannel, readClipboard, requireSuccess, type RiskPrompt, tmuxSession, type ZmodemRequest } from "@/pages/terminal/terminal-shared";
import { readScrollback, scrollbackKey, type TabState, touchKeys, writeScrollback } from "@/pages/terminal/terminal-tabs";
import { type SessionHandle, TerminalSession } from "@/pages/terminal/terminal-session";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Slider } from "@/components/ui/slider";
import { Textarea } from "@/components/ui/textarea";
import { useDefaultHost } from "@/lib/use-default-host";

let tabSeed = 0;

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
    void fetchEmergencyHosts(controller.signal).then(setEmergencyHosts);
    return () => controller.abort();
  }, [desktop]);
  const [emergencyHosts, setEmergencyHosts] = useState<EmergencyHost[]>([]);
  const [emergencyOpen, setEmergencyOpen] = useState(false);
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
  const [aiOpen, setAIOpen] = useState(false);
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

  const fallbackHost = useDefaultHost(hosts.data?.hosts);
  useEffect(() => {
    if (!preferredHostId && !selectedHostId && fallbackHost) setSelectedHostId(fallbackHost.id, { syncUrl: false });
  }, [fallbackHost, hosts.data, preferredHostId, selectedHostId, setSelectedHostId]);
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
  const snapshot = useCallback(() => handles.current.get(activeTab)?.snapshot() || "", [activeTab]);
  const activeState = tabs.find((tab) => tab.id === activeTab);
  const updateTab = useCallback((id: string, state: Partial<TabState>) => setTabs((items) => items.map((tab) => (tab.id === id ? { ...tab, ...state } : tab))), []);
  // Two tabs side by side; the active one of them gets the keyboard.
  const [panes, setPanes] = useState<[string, string] | null>(null);
  const [broadcast, setBroadcast] = useState(false);
  const broadcastRef = useRef(broadcast);
  broadcastRef.current = broadcast;
  const [riskPrompt, setRiskPrompt] = useState<(RiskPrompt & { resolve: (ok: boolean) => void }) | null>(null);
  const [zmodem, setZmodem] = useState<(ZmodemRequest & { hostId: string; dir: string; files?: File[]; entries?: FileSystemEntry[] }) | null>(null);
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
  function openInFiles(target: string, path: string, files?: File[], entries?: FileSystemEntry[]) {
    queueFiles({ hostId: target, path, files, entries });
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
                <Input className="h-9 w-full rounded-md border bg-background px-3 font-mono text-sm" value={zmodem.dir} placeholder={tx("例如 /root（终端没有报告当前目录）", "e.g. /root (the shell did not report its directory)")} onChange={(event) => setZmodem({ ...zmodem, dir: event.target.value })} />
              </label>
              {zmodem.files && (
                <ul className="max-h-40 space-y-1 overflow-auto">
                  {zmodem.entries?.map((entry, index) => <li key={`${entry.name}-${index}`} className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-xs">{entry.isDirectory ? <FolderOpen className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" /> : null}<span className="min-w-0 flex-1 truncate font-mono">{entry.isDirectory ? `${entry.name}/` : entry.name}</span></li>)}
                  {!zmodem.entries && zmodem.files.map((file, index) => <li key={`${file.name}-${index}`} className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-xs"><span className="min-w-0 flex-1 truncate font-mono">{file.name}</span><span className="tabular-nums text-muted-foreground">{formatBytes(file.size)}</span></li>)}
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
            {zmodem?.kind === "upload" && <Button disabled={Boolean(zmodem.files) && !zmodem.dir.trim().startsWith("/")} onClick={() => { const target = zmodem; const dir = target.dir.trim(); setZmodem(null); if (dir.startsWith("/")) openInFiles(target.hostId, dir, target.files, target.entries); else window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(target.hostId)}/files` } })); }}><FolderOpen className="h-4 w-4" />{zmodem.files ? tx("上传", "Upload") : tx("在文件管理中上传", "Upload in the file manager")}</Button>}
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
              <Select aria-label={t("common.selectHost")} value={hostId} onChange={(event) => setSelectedHostId(event.target.value)} className="w-auto h-10 rounded-md border bg-background px-3 text-sm">
                <option value="">{t("common.selectHost")}</option>
                {hosts.data?.hosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}
              </Select>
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
              const tabName = tab.hostId && isEmergencySsh(tab.hostId) ? localShellName(tab.hostId) : tab.hostId && isLocalShell(tab.hostId) ? `${tx("本机", "Local")} ${localShellName(tab.hostId)}` : tabHost?.name || tabHost?.address || tx("终端", "Terminal");
              return (
                <div key={tab.id} className={`group flex shrink-0 items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${tab.id === activeTab ? "border-primary/40 bg-background shadow-sm" : panes?.includes(tab.id) ? "border-border bg-background/60" : "border-transparent text-muted-foreground hover:bg-background/60"}`}>
                  <PlainButton type="button" className="flex items-center gap-1.5" onClick={() => selectTab(tab.id)}>
                    {tab.connecting ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className={`h-1.5 w-1.5 rounded-full ${tab.connected ? "bg-emerald-500" : "bg-slate-400"}`} />}
                    <TerminalSquare className="h-3.5 w-3.5" />
                    <span>{tabName} #{tab.title}</span>
                  </PlainButton>
                  <PlainButton type="button" aria-label={tx("关闭标签", "Close tab")} className="rounded p-0.5 opacity-60 hover:bg-muted hover:opacity-100" onClick={() => closeTab(tab.id)}><X className="h-3 w-3" /></PlainButton>
                </div>
              );
            })}
            <Button size="icon" variant="ghost" className="h-7 w-7 shrink-0" onClick={() => addTab()} disabled={!ready} title={tx("新建终端标签", "New terminal tab")} aria-label={tx("新建终端标签", "New terminal tab")}><Plus className="h-3.5 w-3.5" /></Button>
            {(otherHosts.length > 0 || localShells.length > 0) && (
              <Select aria-label={tx("在其他主机或本机打开终端", "Open a terminal on another host or this computer")} title={tx("在其他主机或本机打开终端（可分屏、广播输入）", "Open a terminal on another host or on this computer (for split view and broadcast)")} value="" onChange={(event) => { if (event.target.value === "emergency:manage") setEmergencyOpen(true); else if (event.target.value) addTab(event.target.value); }} className="h-7 w-7 shrink-0 cursor-pointer appearance-none rounded-md bg-transparent text-center text-xs text-muted-foreground hover:bg-background/60">
                <option value="">⊕</option>
                {otherHosts.length > 0 && <optgroup label={tx("其他主机", "Other hosts")}>{otherHosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</optgroup>}
                {localShells.length > 0 && <optgroup label={tx("本机终端", "This computer")}>{localShells.map((kind) => <option key={kind} value={LOCAL_SHELL_PREFIX + kind}>{localShellName(LOCAL_SHELL_PREFIX + kind)}</option>)}</optgroup>}
                {localShells.length > 0 && <optgroup label={t("emergencySsh.group")}>{emergencyHosts.map((item) => <option key={item.id} value={EMERGENCY_SSH_PREFIX + item.id}>{item.name} · {item.user}@{item.address}</option>)}<option value="emergency:manage">{t("emergencySsh.manage")}</option></optgroup>}
              </Select>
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
            <PlainButton type="button" className="min-w-8 rounded px-1 text-center text-xs tabular-nums text-muted-foreground hover:bg-muted" onClick={() => setPrefs((value) => ({ ...value, fontSize: 13 }))} title={tx("恢复默认字号", "Reset font size")}>{prefs.fontSize}px</PlainButton>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => setFont(1)} title={tx("放大字号", "Larger font")} aria-label={tx("放大字号", "Larger font")}><Plus className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.clear()} title={tx("清屏", "Clear")} aria-label={tx("清屏", "Clear")}><Eraser className="h-4 w-4" /></Button>
            <Button size="sm" variant="ghost" className="h-8 px-2 text-xs font-mono" onClick={() => current?.interrupt()} disabled={!connected} title={tx("发送中断信号", "Send interrupt")}>^C</Button>
            <Button size="icon" variant={aiOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setAIOpen((value) => !value)} title={tx("问 AI：解释选中内容或最近的输出", "Ask AI about the selection or recent output")} aria-label={tx("问 AI", "Ask AI")}><Sparkles className="h-4 w-4" /></Button>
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
            <Input autoFocus value={searchTerm} onChange={(event) => setSearchTerm(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") runSearch(!event.shiftKey); if (event.key === "Escape") { setSearchOpen(false); current?.clearSearch(); } }} placeholder={tx("在输出中搜索（Enter 下一个，Shift+Enter 上一个）", "Search output (Enter next, Shift+Enter previous)")} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-xs" />
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => runSearch(false)} aria-label={tx("上一个", "Previous")}><ArrowUp className="h-3.5 w-3.5" /></Button>
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => runSearch(true)} aria-label={tx("下一个", "Next")}><ArrowDown className="h-3.5 w-3.5" /></Button>
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => { setSearchOpen(false); current?.clearSearch(); }} aria-label={tx("关闭搜索", "Close search")}><X className="h-3.5 w-3.5" /></Button>
          </div>
        )}
        {settingsOpen && (
          <div className="grid gap-3 border-b px-3 py-2.5 text-xs sm:grid-cols-4">
            <label className="space-y-1"><span className="text-muted-foreground">{tx("配色主题", "Theme")}</span><Select value={prefs.theme} onChange={(event) => setPrefs((value) => ({ ...value, theme: event.target.value }))} className="h-8 w-full rounded-md border bg-background px-2">{Object.entries(terminalThemes).map(([key, value]) => <option key={key} value={key}>{tx(value.label[0], value.label[1])}</option>)}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{tx("字号", "Font size")}</span><Slider min={9} max={28} value={prefs.fontSize} onChange={(event) => setPrefs((value) => ({ ...value, fontSize: Number(event.target.value) }))} className="w-full" /></label>
            <label className="flex items-center gap-2 pt-4"><Checkbox checked={prefs.copyOnSelect} onChange={(event) => setPrefs((value) => ({ ...value, copyOnSelect: event.target.checked }))} />{tx("选中即复制", "Copy on select")}</label>
            <label className="flex items-center gap-2 pt-4"><Checkbox checked={prefs.autoReconnect} onChange={(event) => setPrefs((value) => ({ ...value, autoReconnect: event.target.checked }))} />{tx("断线自动重连", "Auto-reconnect")}</label>
            <label className="flex items-start gap-2 sm:col-span-2" title={tx("Linux 主机需安装 tmux；同一编号的标签回到同一会话。关闭标签不会结束会话，在终端里输入 exit 结束。桌面客户端本身就会保留会话。", "Linux hosts need tmux; a tab with the same number returns to the same session. Closing a tab keeps the session; type exit to end it. The desktop client keeps its sessions anyway.")}><Checkbox className="mt-0.5" checked={prefs.persistent} onChange={(event) => setPrefs((value) => ({ ...value, persistent: event.target.checked }))} /><span>{tx("持久会话（tmux）：断线或刷新后回到原来的会话", "Persistent sessions (tmux): come back to the same session after a disconnect or reload")}</span></label>
            <label className="flex items-start gap-2 sm:col-span-2"><Checkbox className="mt-0.5" checked={prefs.confirmRisky} onChange={(event) => setPrefs((value) => ({ ...value, confirmRisky: event.target.checked }))} /><span>{tx("执行高危命令前确认（rm -rf /、mkfs、reboot 等）", "Confirm high-risk commands first (rm -rf /, mkfs, reboot…)")}</span></label>
            <p className="text-micro text-muted-foreground sm:col-span-4">{tx("快捷键：选中文字后 Ctrl+C（或 Ctrl+Shift+C）复制，没有选中时 Ctrl+C 仍是中断；Ctrl+V 粘贴；右键有选中则复制。通过 HTTP 访问时右键无法读取剪贴板，会弹出粘贴框，直接用 Ctrl+V 即可。", "Shortcuts: with a selection Ctrl+C (or Ctrl+Shift+C) copies, without one Ctrl+C still interrupts; Ctrl+V pastes; right-click copies a selection. Over plain HTTP right-click cannot read the clipboard and opens a paste box; just use Ctrl+V.")}</p>
          </div>
        )}
        {pasteOpen && (
          <div className="space-y-2 border-b px-3 py-2.5 text-xs">
            <p className="text-muted-foreground">{tx("浏览器不允许直接读取剪贴板，请把内容粘贴到下面（Ctrl+V），再点「发送」。", "The browser does not allow reading the clipboard here; paste below (Ctrl+V) and click Send.")}</p>
            <Textarea autoFocus value={pasteText} onChange={(event) => setPasteText(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) sendPaste(); }} rows={3} className="w-full rounded-md border bg-background p-2 font-mono" />
            <div className="flex gap-2"><Button size="sm" onClick={sendPaste} disabled={!pasteText}>{tx("发送到终端", "Send")}</Button><Button size="sm" variant="outline" onClick={() => setPasteOpen(false)}>{t("common.cancel")}</Button></div>
          </div>
        )}
        {broadcast && (
          <div className="flex items-center gap-2 border-b bg-amber-500/10 px-3 py-1 text-xs text-amber-700 dark:text-amber-300">
            <Radio className="h-3.5 w-3.5" />
            <span className="min-w-0 flex-1">{tx("广播输入已开启：在当前终端键入的内容会同时发送到其他 {n} 个已连接的终端。", "Broadcast is on: what you type here also goes to the {n} other connected terminals.", { n: tabs.filter((tab) => tab.id !== activeTab && tab.connected).length })}</span>
            <PlainButton type="button" className="rounded px-1.5 hover:bg-amber-500/20" onClick={() => setBroadcast(false)}>{tx("关闭", "Turn off")}</PlainButton>
          </div>
        )}
        {connected && !/windows/i.test(String(host?.os || "")) && (
          <div className="no-scrollbar flex items-center gap-1.5 overflow-x-auto border-b bg-muted/20 px-2.5 py-1 text-xs">
            <span className="shrink-0 font-medium text-muted-foreground">{t("terminalQuick.label")}:</span>
            {[
              { label: t("terminalQuick.diskTop"), cmd: "du -xhd1 / 2>/dev/null | sort -hr | head -n 15\n" },
              { label: t("terminalQuick.memLoad"), cmd: "free -h && uptime\n" },
              { label: t("terminalQuick.ports"), cmd: "ss -tulpn\n" },
              { label: t("terminalQuick.dockerPs"), cmd: "docker ps --format 'table {{.Names}}\\t{{.Status}}\\t{{.Ports}}'\n" },
              { label: t("terminalQuick.nginxReload"), cmd: "nginx -t && systemctl reload nginx\n" },
              { label: t("terminalQuick.errLogs"), cmd: "journalctl -p err -n 40 --no-pager\n" },
            ].map((item) => (
              <PlainButton
                key={item.label}
                type="button"
                onClick={() => current?.send(item.cmd)}
                className="shrink-0 rounded-md border border-border/70 bg-background px-2 py-0.5 text-micro text-foreground transition-colors hover:border-primary/50 hover:text-primary"
              >
                {item.label}
              </PlainButton>
            ))}
            <PlainButton
              type="button"
              onClick={() => setSnippetsOpen((v) => !v)}
              className="ml-auto shrink-0 rounded-md px-2 py-0.5 text-micro text-primary hover:underline"
            >
              {t("terminalQuick.moreSnippets")}
            </PlainButton>
          </div>
        )}
        <div className="flex min-h-0 flex-1">
          <div className={`relative flex min-w-0 flex-1 ${panes ? "gap-px bg-border" : ""} ${compact ? "min-h-[320px]" : "min-h-72"}`}>
            {hostId ? tabs.map((tab) => {
              const tabHostId = tab.hostId || hostId;
              const local = isLocalShell(tab.hostId);
              const tabHost = tab.hostId ? hostList.find((item) => item.id === tab.hostId) : host;
              const tabMode = tab.hostId ? String(tabHost?.connectionMode || "agent").toLowerCase() : mode;
              const windowsHost = (local && !isEmergencySsh(tab.hostId)) || /windows/i.test(String(tabHost?.os || ""));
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
                  onDropFiles={local || windowsHost ? undefined : (files, cwd, entries) => setZmodem({ kind: "upload", line: "", cwd, hostId: tabHostId, dir: cwd, files, entries })}
                  onOpenPath={local || windowsHost ? undefined : (path) => openInFiles(tabHostId, path)}
                  onPointer={() => { if (tab.id !== activeTab) setActiveTab(tab.id); }}
                />
              );
            }) : <div className="grid h-full place-items-center text-sm text-muted-foreground">{t("core.chooseHost")}</div>}
          </div>
          {aiOpen && <Suspense fallback={null}><TerminalAISidebar hostId={isLocalShell(activeState?.hostId) ? undefined : activeState?.hostId || hostId || undefined} connected={connected} snapshot={snapshot} onInsert={(command) => current?.paste(command)} /></Suspense>}
          {snippetsOpen && <SnippetSidebar hostId={isLocalShell(activeState?.hostId) ? undefined : activeState?.hostId || hostId || undefined} isAdmin={isAdmin} connected={connected} onSend={(text) => current?.send(text)} />}
          {emergencyOpen && <EmergencySshDialog onClose={() => setEmergencyOpen(false)} onChanged={() => void fetchEmergencyHosts().then(setEmergencyHosts)} />}
        </div>
        {/* Phones have no Esc, Tab, Ctrl or arrow keys: tap them here. The
            buttons never take focus, so the soft keyboard stays open. */}
        <div className="no-scrollbar flex gap-1 overflow-x-auto border-t bg-muted/40 px-2 py-1.5 md:hidden" aria-label={tx("快捷按键", "Special keys")}>
          {touchKeys.map(([label, sequence]) => <PlainButton key={label} type="button" disabled={!connected} onPointerDown={(event) => event.preventDefault()} onClick={() => current?.send(sequence)} className="h-9 min-w-[2.75rem] shrink-0 rounded-lg border bg-card px-2 font-mono text-xs active:bg-primary active:text-primary-foreground disabled:opacity-40">{label}</PlainButton>)}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t bg-muted/30 px-3 py-1 text-micro text-muted-foreground">
          <Badge data-testid="terminal-connection-status" variant={connected ? "success" : "secondary"}>{activeState?.label || tx("未连接", "Not connected")}</Badge>
          <span>{host?.name || host?.address || "—"}</span>
          <span>{footerChannel(mode === "direct" ? "SSH" : "Agent", activeState?.channel)}</span>
          {activeState?.size && <span className="tabular-nums">{activeState.size}</span>}
          <span className="ml-auto hidden sm:inline">{tx("选中后 Ctrl+C 复制", "select + Ctrl+C copy")} · Ctrl+V {tx("粘贴", "paste")} · {tx("右键 复制/粘贴", "right-click copy/paste")}</span>
        </div>
      </div>
    </div>
  );
}

export { copyText, readClipboard };

export { terminalThemes, loadTerminalPrefs, type TerminalPrefs } from "@/lib/terminal-prefs";
