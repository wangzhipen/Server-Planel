// The terminal page: tabs and splits of terminal sessions on one host.
import { PageBarActions } from "@/components/page-bar-actions";
import { Suspense, lazy, useCallback, useEffect, useRef, useState } from "react";
import { ArrowDown, ArrowUp, ClipboardCopy, ClipboardPaste, Download, Eraser, Loader2, Maximize2, Minus, Plus, Search, Settings2, TerminalSquare, Wifi, X, XCircle, Zap, Sparkles, Film, Layers, Columns2, Radio, ShieldAlert, FolderOpen } from "lucide-react";
import { BatchExecDialog, RecordingsDialog } from "@/pages/terminal-extras";
import { SnippetSidebar } from "@/pages/terminal-snippets";
import "@/i18n/pages/terminal-quick";
import "@/i18n/pages/windows-workbench";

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
import "@/i18n/pages/terminal-page";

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
      toast(t("terminalPage.atMost8Terminals"));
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
    if (!found) toast(t("terminalPage.noMatch"), searchTerm);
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
            <DialogTitle className="flex items-center gap-2"><ShieldAlert className="h-5 w-5 text-destructive" />{t("terminalPage.runAHighRisk")}</DialogTitle>
            <DialogDescription>{riskPrompt ? t("terminalPage.thisCommandItMay", { reason: tx(riskPrompt.risk.zh, riskPrompt.risk.en) }) : ""}</DialogDescription>
          </DialogHeader>
          <code className="block max-h-40 overflow-auto whitespace-pre-wrap break-all rounded-md bg-muted p-2 font-mono text-xs">{riskPrompt?.line}</code>
          {broadcast && <p className="text-xs text-amber-600 dark:text-amber-400">{t("terminalPage.broadcastIsOnThe")}</p>}
          <DialogFooter>
            <Button variant="outline" autoFocus onClick={() => answerRisk(false)}>{t("terminalPage.donTRun")}</Button>
            <Button variant="destructive" onClick={() => answerRisk(true)}>{t("terminalPage.runIt")}</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={zmodem !== null} onOpenChange={(open) => { if (!open) setZmodem(null); }}>
        <DialogContent className="max-w-lg">
          <DialogHeader>
            <DialogTitle>{zmodem?.files ? t("terminalPage.uploadDroppedFiles") : zmodem?.kind === "upload" ? t("terminalPage.uploadAFileRz") : t("terminalPage.downloadFilesSz")}</DialogTitle>
            <DialogDescription>{zmodem?.files ? t("terminalPage.theFilesUploadInto") : t("terminalPage.theWebTerminalDoes", { cmd: zmodem?.kind === "upload" ? "rz" : "sz" })}</DialogDescription>
          </DialogHeader>
          {zmodem && (
            <div className="space-y-3 text-sm">
              <label className="block space-y-1">
                <span className="text-xs text-muted-foreground">{zmodem.kind === "upload" ? t("terminalPage.uploadInto") : t("terminalPage.directoryForRelativeNames")}</span>
                <Input className="h-9 w-full rounded-md border bg-background px-3 font-mono text-sm" value={zmodem.dir} placeholder={t("terminalPage.eGRootThe")} onChange={(event) => setZmodem({ ...zmodem, dir: event.target.value })} />
              </label>
              {zmodem.files && (
                <ul className="max-h-40 space-y-1 overflow-auto">
                  {zmodem.entries?.map((entry, index) => <li key={`${entry.name}-${index}`} className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-xs">{entry.isDirectory ? <FolderOpen className="h-3.5 w-3.5 shrink-0 text-muted-foreground" aria-hidden="true" /> : null}<span className="min-w-0 flex-1 truncate font-mono">{entry.isDirectory ? `${entry.name}/` : entry.name}</span></li>)}
                  {!zmodem.entries && zmodem.files.map((file, index) => <li key={`${file.name}-${index}`} className="flex items-center gap-2 rounded-md border px-2 py-1.5 text-xs"><span className="min-w-0 flex-1 truncate font-mono">{file.name}</span><span className="tabular-nums text-muted-foreground">{formatBytes(file.size)}</span></li>)}
                </ul>
              )}
              {zmodem.kind === "download" && (
                <ul className="space-y-1">
                  {szFiles(zmodem.line).length === 0 && <li className="text-xs text-muted-foreground">{t("terminalPage.noFileNamesWere")}</li>}
                  {szFiles(zmodem.line).map((file) => {
                    const path = resolveRemotePath(zmodem.dir.trim(), file);
                    return (
                      <li key={file} className="flex items-center gap-2 rounded-md border px-2 py-1.5">
                        <code className="min-w-0 flex-1 truncate font-mono text-xs" title={path || file}>{path || file}</code>
                        {path ? <a className="inline-flex h-7 items-center gap-1 rounded-md border px-2 text-xs hover:bg-muted" href={`/api/v8/hosts/${encodeURIComponent(zmodem.hostId)}/files/download?path=${encodeURIComponent(path)}`} download><Download className="h-3.5 w-3.5" />{t("terminalPage.download")}</a> : <span className="text-xs text-muted-foreground">{t("terminalPage.enterTheDirectory")}</span>}
                      </li>
                    );
                  })}
                </ul>
              )}
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setZmodem(null)}>{t("common.cancel")}</Button>
            {zmodem?.kind === "upload" && <Button disabled={Boolean(zmodem.files) && !zmodem.dir.trim().startsWith("/")} onClick={() => { const target = zmodem; const dir = target.dir.trim(); setZmodem(null); if (dir.startsWith("/")) openInFiles(target.hostId, dir, target.files, target.entries); else window.dispatchEvent(new CustomEvent("server-panel:navigate", { detail: { path: `/hosts/${encodeURIComponent(target.hostId)}/files` } })); }}><FolderOpen className="h-4 w-4" />{zmodem.files ? t("terminalPage.upload") : t("terminalPage.uploadInTheFile")}</Button>}
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {!compact && (
        <div className="flex flex-col justify-between gap-3 md:flex-row md:items-end">
          <div>
            <p className="text-2xl font-semibold tracking-tight">{t("nav.terminal.label")}</p>
            <p className="mt-1 text-sm text-muted-foreground">{t("terminalPage.tabbedInteractiveTerminalSplit")}</p>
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
              const tabName = tab.hostId && isEmergencySsh(tab.hostId) ? localShellName(tab.hostId) : tab.hostId && isLocalShell(tab.hostId) ? `${t("terminalPage.local")} ${localShellName(tab.hostId)}` : tabHost?.name || tabHost?.address || t("terminalPage.terminal");
              return (
                <div key={tab.id} className={`group flex shrink-0 items-center gap-1.5 rounded-md border px-2 py-1 text-xs ${tab.id === activeTab ? "border-primary/40 bg-background shadow-sm" : panes?.includes(tab.id) ? "border-border bg-background/60" : "border-transparent text-muted-foreground hover:bg-background/60"}`}>
                  <PlainButton type="button" className="flex items-center gap-1.5" onClick={() => selectTab(tab.id)}>
                    {tab.connecting ? <Loader2 className="h-3 w-3 animate-spin" /> : <span className={`h-1.5 w-1.5 rounded-full ${tab.connected ? "bg-emerald-500" : "bg-slate-400"}`} />}
                    <TerminalSquare className="h-3.5 w-3.5" />
                    <span>{tabName} #{tab.title}</span>
                  </PlainButton>
                  <PlainButton type="button" aria-label={t("terminalPage.closeTab")} className="rounded p-0.5 opacity-60 hover:bg-muted hover:opacity-100" onClick={() => closeTab(tab.id)}><X className="h-3 w-3" /></PlainButton>
                </div>
              );
            })}
            <Button size="icon" variant="ghost" className="h-7 w-7 shrink-0" onClick={() => addTab()} disabled={!ready} title={t("terminalPage.newTerminalTab")} aria-label={t("terminalPage.newTerminalTab")}><Plus className="h-3.5 w-3.5" /></Button>
            {(otherHosts.length > 0 || localShells.length > 0) && (
              <Select aria-label={t("terminalPage.openATerminalOn")} title={t("terminalPage.openATerminalOn2")} value="" onChange={(event) => { if (event.target.value === "emergency:manage") setEmergencyOpen(true); else if (event.target.value) addTab(event.target.value); }} className="h-7 w-7 shrink-0 cursor-pointer appearance-none rounded-md bg-transparent text-center text-xs text-muted-foreground hover:bg-background/60">
                <option value="">⊕</option>
                {otherHosts.length > 0 && <optgroup label={t("terminalPage.otherHosts")}>{otherHosts.map((item) => <option key={item.id} value={item.id}>{item.name || item.address}</option>)}</optgroup>}
                {localShells.length > 0 && <optgroup label={t("terminalPage.thisComputer")}>{localShells.map((kind) => <option key={kind} value={LOCAL_SHELL_PREFIX + kind}>{localShellName(LOCAL_SHELL_PREFIX + kind)}</option>)}</optgroup>}
                {localShells.length > 0 && <optgroup label={t("emergencySsh.group")}>{emergencyHosts.map((item) => <option key={item.id} value={EMERGENCY_SSH_PREFIX + item.id}>{item.name} · {item.user}@{item.address}</option>)}<option value="emergency:manage">{t("emergencySsh.manage")}</option></optgroup>}
              </Select>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-0.5">
            <Button size="icon" variant={panes ? "secondary" : "ghost"} className={iconButton} onClick={toggleSplit} disabled={!ready} title={t("terminalPage.splitSideBySide")} aria-label={t("terminalPage.split")}><Columns2 className="h-4 w-4" /></Button>
            <Button size="icon" variant={broadcast ? "secondary" : "ghost"} className={`${iconButton} ${broadcast ? "text-amber-600 dark:text-amber-400" : ""}`} onClick={() => setBroadcast((value) => !value)} disabled={tabs.length < 2} title={t("terminalPage.broadcastTypingGoesTo")} aria-label={t("terminalPage.broadcastInput")} aria-pressed={broadcast}><Radio className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
            {connected ? (
              <Button size="sm" variant="ghost" className="h-8" onClick={() => current?.disconnect()}><XCircle className="h-3.5 w-3.5" />{t("core.disconnect")}</Button>
            ) : (
              <Button size="sm" className="h-8" onClick={() => current?.reconnect()} disabled={!ready || activeState?.connecting}>{activeState?.connecting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Wifi className="h-3.5 w-3.5" />}{activeState?.label ? t("terminalPage.reconnect") : t("core.connect")}</Button>
            )}
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.copySelection()} title={t("terminalPage.copySelectionCtrlShift")} aria-label={t("terminalPage.copy")}><ClipboardCopy className="h-4 w-4" /></Button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.paste()} disabled={!connected} title={t("terminalPage.pasteCtrlVCtrl")} aria-label={t("terminalPage.paste")}><ClipboardPaste className="h-4 w-4" /></Button>
            <Button size="icon" variant={searchOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setSearchOpen((value) => !value)} title={t("terminalPage.searchOutput")} aria-label={t("terminalPage.search")}><Search className="h-4 w-4" /></Button>
            <Button size="icon" variant={snippetsOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setSnippetsOpen((value) => !value)} title={t("terminalPage.snippets")} aria-label={t("terminalPage.snippets")}><Zap className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => setFont(-1)} title={t("terminalPage.smallerFont")} aria-label={t("terminalPage.smallerFont")}><Minus className="h-4 w-4" /></Button>
            <PlainButton type="button" className="min-w-8 rounded px-1 text-center text-xs tabular-nums text-muted-foreground hover:bg-muted" onClick={() => setPrefs((value) => ({ ...value, fontSize: 13 }))} title={t("terminalPage.resetFontSize")}>{prefs.fontSize}px</PlainButton>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => setFont(1)} title={t("terminalPage.largerFont")} aria-label={t("terminalPage.largerFont")}><Plus className="h-4 w-4" /></Button>
            <span className="mx-1 h-5 w-px bg-border" />
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.clear()} title={t("terminalPage.clear")} aria-label={t("terminalPage.clear")}><Eraser className="h-4 w-4" /></Button>
            <Button size="sm" variant="ghost" className="h-8 px-2 text-xs font-mono" onClick={() => current?.interrupt()} disabled={!connected} title={t("terminalPage.sendInterrupt")}>^C</Button>
            <Button size="icon" variant={aiOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setAIOpen((value) => !value)} title={t("terminalPage.askAiAboutThe")} aria-label={t("terminalPage.askAi")}><Sparkles className="h-4 w-4" /></Button>
            <Button size="icon" variant="ghost" className={iconButton} onClick={() => current?.download()} title={t("terminalPage.exportSessionLog")} aria-label={t("terminalPage.exportLog")}><Download className="h-4 w-4" /></Button>
            {isAdmin && <Button size="icon" variant="ghost" className={iconButton} onClick={() => setBatchOpen(true)} title={t("terminalPage.runOnSeveralHosts")} aria-label={t("terminalPage.runOnSeveralHosts")}><Layers className="h-4 w-4" /></Button>}
            {isAdmin && <Button size="icon" variant="ghost" className={iconButton} onClick={() => setRecordingsOpen(true)} title={t("terminalPage.terminalRecordings")} aria-label={t("terminalPage.terminalRecordings")}><Film className="h-4 w-4" /></Button>}
            <Button size="icon" variant="ghost" className={iconButton} onClick={toggleFullscreen} title={t("core.fullscreen")} aria-label={t("core.fullscreen")}><Maximize2 className="h-4 w-4" /></Button>
            <Button size="icon" variant={settingsOpen ? "secondary" : "ghost"} className={iconButton} onClick={() => setSettingsOpen((value) => !value)} title={t("terminalPage.terminalSettings")} aria-label={t("terminalPage.terminalSettings")}><Settings2 className="h-4 w-4" /></Button>
          </div>
        </div>
        {searchOpen && (
          <div className="flex items-center gap-2 border-b px-3 py-1.5">
            <Search className="h-3.5 w-3.5 text-muted-foreground" />
            <Input autoFocus value={searchTerm} onChange={(event) => setSearchTerm(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") runSearch(!event.shiftKey); if (event.key === "Escape") { setSearchOpen(false); current?.clearSearch(); } }} placeholder={t("terminalPage.searchOutputEnterNext")} className="h-8 min-w-0 flex-1 rounded-md border bg-background px-2 text-xs" />
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => runSearch(false)} aria-label={t("terminalPage.previous")}><ArrowUp className="h-3.5 w-3.5" /></Button>
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => runSearch(true)} aria-label={t("terminalPage.next")}><ArrowDown className="h-3.5 w-3.5" /></Button>
            <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => { setSearchOpen(false); current?.clearSearch(); }} aria-label={t("terminalPage.closeSearch")}><X className="h-3.5 w-3.5" /></Button>
          </div>
        )}
        {settingsOpen && (
          <div className="grid gap-3 border-b px-3 py-2.5 text-xs sm:grid-cols-4">
            <label className="space-y-1"><span className="text-muted-foreground">{t("terminalPage.theme")}</span><Select value={prefs.theme} onChange={(event) => setPrefs((value) => ({ ...value, theme: event.target.value }))} className="h-8 w-full rounded-md border bg-background px-2">{Object.entries(terminalThemes).map(([key, value]) => <option key={key} value={key}>{tx(value.label[0], value.label[1])}</option>)}</Select></label>
            <label className="space-y-1"><span className="text-muted-foreground">{t("terminalPage.fontSize")}</span><Slider min={9} max={28} value={prefs.fontSize} onChange={(event) => setPrefs((value) => ({ ...value, fontSize: Number(event.target.value) }))} className="w-full" /></label>
            <label className="flex items-center gap-2 pt-4"><Checkbox checked={prefs.copyOnSelect} onChange={(event) => setPrefs((value) => ({ ...value, copyOnSelect: event.target.checked }))} />{t("terminalPage.copyOnSelect")}</label>
            <label className="flex items-center gap-2 pt-4"><Checkbox checked={prefs.autoReconnect} onChange={(event) => setPrefs((value) => ({ ...value, autoReconnect: event.target.checked }))} />{t("terminalPage.autoReconnect")}</label>
            <label className="flex items-start gap-2 sm:col-span-2" title={t("terminalPage.linuxHostsNeedTmux")}><Checkbox className="mt-0.5" checked={prefs.persistent} onChange={(event) => setPrefs((value) => ({ ...value, persistent: event.target.checked }))} /><span>{t("terminalPage.persistentSessionsTmuxCome")}</span></label>
            <label className="flex items-start gap-2 sm:col-span-2"><Checkbox className="mt-0.5" checked={prefs.confirmRisky} onChange={(event) => setPrefs((value) => ({ ...value, confirmRisky: event.target.checked }))} /><span>{t("terminalPage.confirmHighRiskCommands")}</span></label>
            <p className="text-micro text-muted-foreground sm:col-span-4">{t("terminalPage.shortcutsWithASelection")}</p>
          </div>
        )}
        {pasteOpen && (
          <div className="space-y-2 border-b px-3 py-2.5 text-xs">
            <p className="text-muted-foreground">{t("terminalPage.theBrowserDoesNot")}</p>
            <Textarea autoFocus value={pasteText} onChange={(event) => setPasteText(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) sendPaste(); }} rows={3} className="w-full rounded-md border bg-background p-2 font-mono" />
            <div className="flex gap-2"><Button size="sm" onClick={sendPaste} disabled={!pasteText}>{t("terminalPage.send")}</Button><Button size="sm" variant="outline" onClick={() => setPasteOpen(false)}>{t("common.cancel")}</Button></div>
          </div>
        )}
        {broadcast && (
          <div className="flex items-center gap-2 border-b bg-amber-500/10 px-3 py-1 text-xs text-amber-700 dark:text-amber-300">
            <Radio className="h-3.5 w-3.5" />
            <span className="min-w-0 flex-1">{t("terminalPage.broadcastIsOnWhat", { n: tabs.filter((tab) => tab.id !== activeTab && tab.connected).length })}</span>
            <PlainButton type="button" className="rounded px-1.5 hover:bg-amber-500/20" onClick={() => setBroadcast(false)}>{t("terminalPage.turnOff")}</PlainButton>
          </div>
        )}
        {connected && (() => {
          const activeHostObj = activeState?.hostId ? hostList.find((item) => item.id === activeState.hostId) : host;
          const isWin = /windows/i.test(String(activeHostObj?.os || host?.os || ""));
          const quickItems = isWin
            ? [
                { label: t("winWb.termDrives"), cmd: "Get-PSDrive -PSProvider FileSystem | Format-Table Name,@{n='UsedGB';e={[math]::Round($_.Used/1GB,2)}},@{n='FreeGB';e={[math]::Round($_.Free/1GB,2)}} -AutoSize\r" },
                { label: t("winWb.termTopCpu"), cmd: "Get-Process | Sort-Object CPU -Descending | Select-Object -First 12 Name,Id,@{n='MemMB';e={[math]::Round($_.WS/1MB,1)}} | Format-Table -AutoSize\r" },
                { label: t("winWb.termPorts"), cmd: "Get-NetTCPConnection -State Listen | Sort-Object LocalPort | Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize\r" },
                { label: t("winWb.termServices"), cmd: "Get-Service | Where-Object Status -eq Running | Select-Object -First 25 Name,DisplayName | Format-Table -AutoSize\r" },
                { label: t("winWb.termEventErrors"), cmd: "Get-WinEvent -FilterHashtable @{LogName='System';Level=1,2,3} -MaxEvents 20 | Format-Table TimeCreated,Id,ProviderName,Message -Wrap\r" },
                { label: t("winWb.termSwitchCmd"), cmd: "cmd.exe\r" },
                { label: t("winWb.termSwitchPwsh"), cmd: "if (Get-Command pwsh -ErrorAction SilentlyContinue) { pwsh } else { Write-Warning 'PowerShell 7 (pwsh) is not installed' }\r" },
              ]
            : [
                { label: t("terminalQuick.diskTop"), cmd: "du -xhd1 / 2>/dev/null | sort -hr | head -n 15\n" },
                { label: t("terminalQuick.memLoad"), cmd: "free -h && uptime\n" },
                { label: t("terminalQuick.ports"), cmd: "ss -tulpn\n" },
                { label: t("terminalQuick.dockerPs"), cmd: "docker ps --format 'table {{.Names}}\\t{{.Status}}\\t{{.Ports}}'\n" },
                { label: t("terminalQuick.nginxReload"), cmd: "nginx -t && systemctl reload nginx\n" },
                { label: t("terminalQuick.errLogs"), cmd: "journalctl -p err -n 40 --no-pager\n" },
              ];
          return (
            <div className="no-scrollbar flex items-center gap-1.5 overflow-x-auto border-b bg-muted/20 px-2.5 py-1 text-xs">
              <span className="shrink-0 font-medium text-muted-foreground">{t("terminalQuick.label")}:</span>
              {quickItems.map((item) => (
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
          );
        })()}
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
                  onDropFiles={local ? undefined : (files, cwd, entries) => setZmodem({ kind: "upload", line: "", cwd: cwd || (windowsHost ? "C:\\" : ""), hostId: tabHostId, dir: cwd || (windowsHost ? "C:\\" : ""), files, entries })}
                  onOpenPath={local ? undefined : (path) => openInFiles(tabHostId, path)}
                  onPointer={() => { if (tab.id !== activeTab) setActiveTab(tab.id); }}
                />
              );
            }) : <div className="grid h-full place-items-center text-sm text-muted-foreground">{t("core.chooseHost")}</div>}
          </div>
          {aiOpen && <Suspense fallback={null}><TerminalAISidebar hostId={isLocalShell(activeState?.hostId) ? undefined : activeState?.hostId || hostId || undefined} connected={connected} snapshot={snapshot} onInsert={(command) => current?.paste(command)} /></Suspense>}
          {snippetsOpen && <SnippetSidebar hostId={isLocalShell(activeState?.hostId) ? undefined : activeState?.hostId || hostId || undefined} isAdmin={isAdmin} connected={connected} windowsHost={/windows/i.test(String((activeState?.hostId ? hostList.find((item) => item.id === activeState.hostId)?.os : host?.os) || ""))} onSend={(text) => current?.send(text)} />}
          {emergencyOpen && <EmergencySshDialog onClose={() => setEmergencyOpen(false)} onChanged={() => void fetchEmergencyHosts().then(setEmergencyHosts)} />}
        </div>
        {/* Phones have no Esc, Tab, Ctrl or arrow keys: tap them here. The
            buttons never take focus, so the soft keyboard stays open. */}
        <div className="no-scrollbar flex gap-1 overflow-x-auto border-t bg-muted/40 px-2 py-1.5 md:hidden" aria-label={t("terminalPage.specialKeys")}>
          {touchKeys.map(([label, sequence]) => <PlainButton key={label} type="button" disabled={!connected} onPointerDown={(event) => event.preventDefault()} onClick={() => current?.send(sequence)} className="h-9 min-w-[2.75rem] shrink-0 rounded-lg border bg-card px-2 font-mono text-xs active:bg-primary active:text-primary-foreground disabled:opacity-40">{label}</PlainButton>)}
        </div>
        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 border-t bg-muted/30 px-3 py-1 text-micro text-muted-foreground">
          <Badge data-testid="terminal-connection-status" variant={connected ? "success" : "secondary"}>{activeState?.label || t("terminalPage.notConnected")}</Badge>
          <span>{host?.name || host?.address || "—"}</span>
          <span>{footerChannel(mode === "direct" ? "SSH" : "Agent", activeState?.channel)}</span>
          {activeState?.size && <span className="tabular-nums">{activeState.size}</span>}
          <span className="ml-auto hidden sm:inline">{t("terminalPage.selectCtrlCCopy")} · Ctrl+V {t("terminalPage.paste2")} · {t("terminalPage.rightClickCopyPaste")}</span>
        </div>
      </div>
    </div>
  );
}

export { copyText, readClipboard };

export { terminalThemes, loadTerminalPrefs, type TerminalPrefs } from "@/lib/terminal-prefs";
