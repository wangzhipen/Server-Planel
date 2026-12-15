// The code editor (IDE): its own section of the panel. A person opens a
// project folder on a Linux host, browsing the host's folders to find it, or,
// in the Windows client, a folder on this computer; then edits, searches,
// runs and configures it, with the assistant working in the same folder. The
// last project opens again by itself.
import "@/i18n/pages/ide";
import "@/i18n/pages/ide-more";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ArrowUp, ChevronRight, Clock, Eye, EyeOff, File, Folder, FolderGit2, FolderOpen, FolderPlus, Globe, House, Loader2, Monitor, RefreshCw, Server, X } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { LoadingState } from "@/components/ui/states";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useNativeEvent } from "@/desktop/native";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-workspace";
import { loadAIFolders, type AIFolders } from "@/lib/ai-workspace-choice";
import { desktopPost, isDesktop } from "@/lib/desktop";
import { browseCrumbs, folderLabel, ideBase, lastWorkspace, parseBrowse, parseWorkspace, parseWorkspaces, rememberWorkspace, type BrowseEntry, type BrowseResult, type IDEWorkspace } from "@/lib/ide";
import { parseTerminals } from "@/lib/ai-side-panel";

const isLocal = (item: IDEWorkspace) => Boolean(item.deviceId || item.backend === "client");
const samePlace = (a: string, b: string) => a.replace(/[\\/]+$/, "").replace(/\\/g, "/").toLowerCase() === b.replace(/[\\/]+$/, "").replace(/\\/g, "/").toLowerCase();
/** Whether a folder on this computer is still one the client was given. */
const stillAdded = (root: string, folders: AIFolders) => folders.folders.some((folder) => { const base = folder.path.replace(/[\\/]+$/, "").replace(/\\/g, "/").toLowerCase(); const here = root.replace(/\\/g, "/").toLowerCase(); return here === base || here.startsWith(base + "/"); });
import { cn } from "@/lib/utils";

const IDEWorkbench = lazy(() => import("@/pages/ide/ide-workbench").then((module) => ({ default: module.IDEWorkbench })));

const noticeKey = "sp.ai.localNoticeSeen";
const browseKey = "sp.ide.browse";

export function IDEPage() {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  // A folder picked in the client opens at once when this is set.
  const adding = useRef(false);
  const [workspace, setWorkspace] = useState<IDEWorkspace | null>(null);
  const hosts = useV8Query("ide-hosts", () => v8Api.call<{ hosts?: V8Host[] }>("GET", "/api/v8/hosts"), [], { retry: 0 });
  const recent = useV8Query("ide-workspaces", () => v8Api.call<unknown>("GET", "/api/v8/ai/workspaces"), [workspace?.id], { retry: 0 });
  const workspaces = useMemo(() => parseWorkspaces(recent.data), [recent.data]);
  const hostNames = useMemo(() => new Map((hosts.data?.hosts || []).map((host) => [host.id, host.name || host.address])), [hosts.data]);
  const tried = useRef(false);

  const choose = useCallback((next: IDEWorkspace | null) => {
    rememberWorkspace(next?.id || "");
    setWorkspace(next);
  }, []);

  // The last project opens again by itself, once (a folder on this
  // computer only while the client still has it).
  useEffect(() => {
    if (tried.current || workspace || !recent.data) return;
    tried.current = true;
    const last = lastWorkspace();
    const found = last ? workspaces.find((item) => item.id === last) : undefined;
    if (!found) return;
    if (!isLocal(found)) { setWorkspace(found); return; }
    if (!isDesktop()) return;
    void loadAIFolders().then((list) => { if (list && stillAdded(found.root, list)) setWorkspace(found); });
  }, [recent.data, workspaces, workspace]);

  /** Opens a recent project; one on this computer whose folder is no longer
   * added to the client is offered to be added again first. */
  const openRecent = useCallback(async (item: IDEWorkspace) => {
    if (!isLocal(item)) return choose(item);
    if (!isDesktop()) return toast(t("ide.openFailed"), t("ide.localOnlyInClient"));
    const list = await loadAIFolders();
    if (list && stillAdded(item.root, list)) return choose(item);
    if (!(await confirm(t("ide.localMissing", { path: item.root }), { title: t("ide.localMissingTitle"), confirmLabel: t("ide.localReAdd") }))) return;
    adding.current = true;
    desktopPost({ t: "aiFolderAdd", name: "ide", path: item.root });
  }, [choose, confirm, t, toast]);

  /** Forgets a project in the recent list (its files stay). */
  const forget = useCallback(async (item: IDEWorkspace, quiet = false) => {
    try {
      await v8Api.call("DELETE", `/api/v8/ai/workspaces/${encodeURIComponent(item.id)}`);
      if (lastWorkspace() === item.id) rememberWorkspace("");
      if (!quiet) toast(t("ide.recentRemoved"), folderLabel(item.root));
      recent.reload();
    } catch (error) {
      if (!quiet) toast(t("ide.actionFailed"), errorMessage(error, t));
    }
  }, [recent, t, toast]);

  /** A folder taken away from the client: its projects leave the recent
   * list, and the terminals the person left open in it close (they hold
   * the folder open in Windows). */
  const folderRemoved = useCallback(async (path: string) => {
    for (const item of workspaces.filter((entry) => isLocal(entry) && samePlace(entry.root, path))) {
      try {
        const open = parseTerminals(item.id, await v8Api.call<unknown>("GET", `${ideBase(item.id)}/terminals`)).filter((term) => term.alive && (!term.runId || term.runId.startsWith("you-")));
        await Promise.all(open.map((term) => v8Api.call("DELETE", `${ideBase(item.id)}/terminals/${encodeURIComponent(term.id)}`).catch(() => undefined)));
      } catch {
        // The client is offline: nothing is open.
      }
      await forget(item, true);
    }
  }, [workspaces, forget]);

  const placeOf = (item: IDEWorkspace) => (item.deviceId || item.backend === "client" ? t("ide.thisComputer") : hostNames.get(item.hostId) || item.hostId);

  if (workspace) {
    return (
      <div className="flex h-[calc(var(--panel-viewport-height,100dvh)-9rem)] min-h-[28rem] flex-col md:h-full" data-testid="ide-page">
        {confirmDialog}
        <Suspense fallback={<LoadingState label={t("ide.loading")} />}>
          <IDEWorkbench key={workspace.id} workspace={workspace} place={placeOf(workspace)} onSwitch={() => choose(null)} onForget={() => { void forget(workspace).then(() => choose(null)); }} />
        </Suspense>
      </div>
    );
  }
  return (
    <div className="mx-auto grid max-w-6xl gap-4 py-4 lg:grid-cols-[minmax(0,1fr)_20rem] lg:items-start" data-testid="ide-page">
      {confirmDialog}
      <div className="grid min-w-0 gap-4">
        {isDesktop() && <LocalFolders onOpened={choose} adding={adding} onRemoved={(path) => void folderRemoved(path)} />}
        <HostBrowser hosts={hosts.data?.hosts || []} hostsLoading={hosts.loading} onOpened={choose} />
      </div>
      <section className="rounded-xl border bg-card p-4 lg:sticky lg:top-4">
        <h2 className="mb-2 flex items-center gap-2 text-sm font-semibold"><Clock className="h-4 w-4 text-muted-foreground" />{t("ide.recent")}</h2>
        {recent.loading && !recent.data ? (
          <LoadingState />
        ) : workspaces.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("ide.recentNone")}</p>
        ) : (
          <ul className="divide-y divide-border/60" data-testid="ide-recent">
            {workspaces.slice(0, 15).map((item) => (
              <li key={item.id} className="group flex items-center gap-1">
                <PlainButton type="button" className="flex min-w-0 flex-1 items-center gap-3 rounded-md px-2 py-2 text-left hover:bg-muted" onClick={() => void openRecent(item)} title={item.root}>
                  {item.deviceId || item.backend === "client" ? <Monitor className="h-4 w-4 shrink-0 text-muted-foreground" /> : <Server className="h-4 w-4 shrink-0 text-muted-foreground" />}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-medium">{folderLabel(item.root)}</span>
                    <span className="block truncate font-mono text-xs text-muted-foreground">{placeOf(item)} · {item.root}</span>
                  </span>
                </PlainButton>
                <Button size="icon" variant="ghost" className="h-7 w-7 shrink-0 opacity-60 group-hover:opacity-100" aria-label={t("ide.recentRemove")} title={t("ide.recentRemove")} onClick={() => void forget(item)}><X className="h-3.5 w-3.5" /></Button>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}

function rememberedBrowse(): { hostId: string; path: string } {
  try {
    const value = JSON.parse(localStorage.getItem(browseKey) || "{}") as { hostId?: unknown; path?: unknown };
    return { hostId: typeof value.hostId === "string" ? value.hostId : "", path: typeof value.path === "string" ? value.path : "" };
  } catch {
    return { hostId: "", path: "" };
  }
}

function markerIcon(markers: string[]) {
  if (markers.includes("wp-config.php") || markers.includes("index.php") || markers.includes("index.html")) return <Globe className="h-4 w-4 shrink-0 text-primary" />;
  if (markers.length > 0) return <FolderGit2 className="h-4 w-4 shrink-0 text-primary" />;
  return <Folder className="h-4 w-4 shrink-0 text-primary/60" />;
}

function Markers({ markers }: { markers: string[] }) {
  if (markers.length === 0) return null;
  return (
    <span className="flex shrink-0 flex-wrap gap-1">
      {markers.slice(0, 3).map((marker) => <Badge key={marker} variant="secondary" className="font-mono">{marker}</Badge>)}
      {markers.length > 3 && <Badge variant="secondary">+{markers.length - 3}</Badge>}
    </span>
  );
}

/** Browses a Linux host's folders, like a file dialog, to open a project. */
function HostBrowser({ hosts, hostsLoading, onOpened }: { hosts: V8Host[]; hostsLoading: boolean; onOpened: (workspace: IDEWorkspace) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const linux = useMemo(() => hosts.filter((host) => host.enabled !== false && !/windows/i.test(host.os || "")), [hosts]);
  const remembered = useRef(rememberedBrowse());
  const [hostId, setHostId] = useState(remembered.current.hostId);
  const chosen = hostId && linux.some((host) => host.id === hostId) ? hostId : linux[0]?.id || "";
  const [dir, setDir] = useState(chosen === remembered.current.hostId ? remembered.current.path : "");
  const [address, setAddress] = useState(dir);
  const [result, setResult] = useState<BrowseResult | null>(null);
  const [failure, setFailure] = useState("");
  const [loading, setLoading] = useState(false);
  const [filter, setFilter] = useState("");
  const [hidden, setHidden] = useState(false);
  const [opening, setOpening] = useState("");
  const [nonce, setNonce] = useState(0);

  useEffect(() => {
    if (!chosen) return;
    let cancelled = false;
    setLoading(true);
    setFailure("");
    const query = dir ? `?${new URLSearchParams({ path: dir }).toString()}` : "";
    v8Api
      .call<{ result?: unknown }>("GET", `/api/v8/ide/hosts/${encodeURIComponent(chosen)}/dirs${query}`)
      .then((response) => {
        if (cancelled) return;
        const parsed = parseBrowse(response.result);
        setResult(parsed);
        setAddress(parsed.path);
        try { localStorage.setItem(browseKey, JSON.stringify({ hostId: chosen, path: parsed.path })); } catch { /* no storage */ }
      })
      .catch((error) => { if (!cancelled) { setResult(null); setFailure(errorMessage(error, t)); } })
      .finally(() => { if (!cancelled) setLoading(false); });
    return () => { cancelled = true; };
  }, [chosen, dir, nonce, t]);

  const go = (next: string) => {
    setFilter("");
    setDir(next);
    setAddress(next);
    if (next === dir) setNonce((value) => value + 1);
  };

  async function open(root: string) {
    if (!chosen || !root) return;
    setOpening(root);
    try {
      const response = await v8Api.call<{ workspace?: unknown }>("POST", "/api/v8/ide/workspaces", { hostId: chosen, root });
      const workspace = parseWorkspace(response.workspace);
      if (!workspace) throw new Error(t("ide.openFailed"));
      onOpened(workspace);
    } catch (error) {
      toast(t("ide.openFailed"), errorMessage(error, t));
    } finally {
      setOpening("");
    }
  }

  const dirs = useMemo(() => {
    const needle = filter.trim().toLowerCase();
    return (result?.dirs || []).filter((entry) => (hidden || !entry.hidden || needle) && (!needle || entry.name.toLowerCase().includes(needle)));
  }, [result, filter, hidden]);
  const hiddenCount = (result?.dirs || []).filter((entry) => entry.hidden).length;

  const row = (entry: BrowseEntry, label: string) => (
    <li key={entry.path} className="group flex items-center gap-2 rounded-md hover:bg-muted">
      <PlainButton type="button" className="flex min-w-0 flex-1 items-center gap-2 px-2 py-1.5 text-left disabled:cursor-default" disabled={!entry.enter} onClick={() => go(entry.path)} title={entry.enter ? entry.path : t("ide.browseSystem")}>
        {markerIcon(entry.markers)}
        <span className={cn("min-w-0 flex-1 truncate text-sm", entry.markers.length > 0 && "font-medium", !entry.enter && "text-muted-foreground")}>{label}</span>
        <Markers markers={entry.markers} />
        {!entry.enter && <Badge variant="outline">{t("ide.browseSystem")}</Badge>}
      </PlainButton>
      {entry.open && (
        <Button size="sm" variant={entry.markers.length > 0 ? "default" : "outline"} className={cn("mr-1 h-7 shrink-0", entry.markers.length === 0 && "opacity-0 focus:opacity-100 group-hover:opacity-100 max-md:opacity-100")} loading={opening === entry.path} disabled={Boolean(opening)} onClick={() => void open(entry.path)}>{t("ide.browseOpen")}</Button>
      )}
    </li>
  );

  return (
    <section className="rounded-xl border bg-card p-4" data-testid="ide-host-browser">
      <div className="flex flex-wrap items-center gap-2">
        <h1 className="flex flex-1 items-center gap-2 text-base font-semibold"><Server className="h-4 w-4 text-primary" />{t("ide.hostProjects")}</h1>
        <Select value={chosen} onChange={(event) => { setHostId(event.target.value); go(""); }} disabled={hostsLoading || linux.length === 0} className="w-auto min-w-[12rem]" aria-label={t("ide.host")} data-testid="ide-host">
          {linux.length === 0 ? <option value="">{hostsLoading ? t("ide.loading") : t("ide.noHosts")}</option> : linux.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
        </Select>
      </div>
      <p className="mt-1 text-xs text-muted-foreground">{t("ide.openHint")} {t("ide.readOnlyNote")}</p>
      {chosen && (
        <>
          <form className="mt-3 flex gap-2" onSubmit={(event) => { event.preventDefault(); go(address.trim()); }}>
            <Button type="button" size="icon" variant="outline" className="shrink-0" aria-label={t("ide.browseStart")} title={t("ide.browseStart")} onClick={() => go("")}><House className="h-4 w-4" /></Button>
            <Button type="button" size="icon" variant="outline" className="shrink-0" aria-label={t("ide.browseUp")} title={t("ide.browseUp")} disabled={!result?.parent} onClick={() => go(result?.parent || "")}><ArrowUp className="h-4 w-4" /></Button>
            <Input value={address} onChange={(event) => setAddress(event.target.value)} placeholder="/var/www/site" spellCheck={false} className="min-w-0 flex-1 font-mono" aria-label={t("ide.addressBar")} data-testid="ide-root" />
            <Button type="submit" variant="outline" className="shrink-0" disabled={!address.trim()}>{t("ide.go")}</Button>
          </form>
          {result?.path && (
            <nav className="mt-2 flex flex-wrap items-center gap-0.5 text-xs" aria-label={t("ide.addressBar")}>
              {browseCrumbs(result.path).map((crumb, index, list) => (
                <span key={crumb.path} className="flex items-center gap-0.5">
                  {index > 0 && <ChevronRight className="h-3 w-3 text-muted-foreground" />}
                  <PlainButton type="button" className={cn("rounded px-1 py-0.5 font-mono hover:bg-muted", index === list.length - 1 && "font-semibold")} onClick={() => go(crumb.path)}>{crumb.name || t("ide.browseRoot")}</PlainButton>
                </span>
              ))}
            </nav>
          )}
        </>
      )}
      <div className="mt-3 min-h-[12rem]">
        {!chosen ? (
          <p className="text-sm text-muted-foreground">{hostsLoading ? t("ide.loading") : t("ide.noHosts")}</p>
        ) : loading && !result ? (
          <LoadingState />
        ) : failure ? (
          <div className="rounded-lg border border-destructive/30 bg-destructive/5 p-3 text-sm" role="alert">
            <p className="font-medium text-destructive">{t("ide.browseFailed")}</p>
            <p className="mt-1 text-muted-foreground">{failure}</p>
            <div className="mt-2 flex flex-wrap gap-2">
              <Button size="sm" variant="outline" onClick={() => setNonce((value) => value + 1)}><RefreshCw className="h-3.5 w-3.5" />{t("ide.retry")}</Button>
              {dir && <Button size="sm" variant="ghost" onClick={() => go("")}><House className="h-3.5 w-3.5" />{t("ide.browseStart")}</Button>}
            </div>
          </div>
        ) : result && !result.path ? (
          <div className={cn("grid gap-3", loading && "opacity-60")}>
            {result.places.length > 0 && (
              <div>
                <h3 className="mb-1 text-xs font-medium text-muted-foreground">{t("ide.browsePlaces")}</h3>
                <div className="flex flex-wrap gap-1.5">
                  {result.places.map((place) => <Button key={place} size="sm" variant="outline" className="font-mono" onClick={() => go(place)}><Folder className="h-3.5 w-3.5" />{place}</Button>)}
                  <Button size="sm" variant="ghost" className="font-mono" onClick={() => go("/")}>/</Button>
                </div>
              </div>
            )}
            <div>
              <h3 className="mb-1 text-xs font-medium text-muted-foreground">{t("ide.browseSuggested")}</h3>
              {result.suggestions.length === 0 ? <p className="text-sm text-muted-foreground">{t("ide.browseNoSuggestions")}</p> : <ul className="grid gap-0.5" data-testid="ide-suggestions">{result.suggestions.map((entry) => row(entry, entry.path))}</ul>}
            </div>
          </div>
        ) : result ? (
          <div className={cn("grid gap-2", loading && "opacity-60")}>
            <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2">
              <span className="flex min-w-0 flex-1 items-center gap-2">
                {markerIcon(result.markers)}
                <span className="truncate font-mono text-sm font-medium" title={result.path}>{folderLabel(result.path) || "/"}</span>
                <Markers markers={result.markers} />
              </span>
              {result.open ? (
                <Button size="sm" loading={opening === result.path} disabled={Boolean(opening)} onClick={() => void open(result.path)} data-testid="ide-open-here"><FolderOpen className="h-3.5 w-3.5" />{t("ide.browseOpenHere")}</Button>
              ) : (
                <span className="text-xs text-muted-foreground">{t("ide.browseNotOpenable")}</span>
              )}
            </div>
            {(result.dirs.length > 8 || hiddenCount > 0) && (
              <div className="flex items-center gap-2">
                <Input value={filter} onChange={(event) => setFilter(event.target.value)} placeholder={t("ide.browseFilter")} className="h-8 min-w-0 flex-1" aria-label={t("ide.browseFilter")} />
                {hiddenCount > 0 && <Button size="sm" variant="ghost" onClick={() => setHidden((value) => !value)} title={t("ide.browseHidden")}>{hidden ? <EyeOff className="h-3.5 w-3.5" /> : <Eye className="h-3.5 w-3.5" />}.{hiddenCount}</Button>}
              </div>
            )}
            {dirs.length === 0 ? (
              <p className="px-2 py-2 text-sm text-muted-foreground">{filter ? t("ide.browseNoMatch") : t("ide.browseEmpty")}</p>
            ) : (
              <ul className="grid max-h-[26rem] gap-0.5 overflow-y-auto" data-testid="ide-dirs">{dirs.map((entry) => row(entry, entry.name))}</ul>
            )}
            {result.files.length > 0 && <FileList files={result.files} />}
            {result.truncated && <p className="text-xs text-muted-foreground">{t("ide.browseTruncated")}</p>}
          </div>
        ) : null}
      </div>
    </section>
  );
}

/** The files in the folder being browsed, so the person sees what is there. */
function FileList({ files }: { files: BrowseResult["files"] }) {
  const { t } = useI18n();
  const [all, setAll] = useState(false);
  const shown = all ? files : files.slice(0, 12);
  return (
    <div className="border-t pt-2">
      <h3 className="mb-1 text-xs font-medium text-muted-foreground">{t("ide.browseFiles")}</h3>
      <ul className="grid gap-x-4 sm:grid-cols-2">
        {shown.map((file) => (
          <li key={file.name} className="flex min-w-0 items-center gap-2 px-2 py-0.5 text-xs text-muted-foreground">
            <File className="h-3.5 w-3.5 shrink-0" />
            <span className="min-w-0 flex-1 truncate font-mono">{file.name}</span>
          </li>
        ))}
      </ul>
      {!all && files.length > shown.length && <PlainButton type="button" className="mt-1 px-2 text-xs text-primary hover:underline" onClick={() => setAll(true)}>{t("ide.browseMoreFiles", { count: files.length - shown.length })}</PlainButton>}
    </div>
  );
}

/** The client's own folders: opened straight away, no Git needed (r519). */
function LocalFolders({ onOpened, adding, onRemoved }: { onOpened: (workspace: IDEWorkspace) => void; adding: { current: boolean }; onRemoved: (path: string) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [folders, setFolders] = useState<AIFolders | null>(null);
  const [opening, setOpening] = useState("");
  // The button waits while Windows' folder dialog is up.
  const [picking, setPicking] = useState(false);
  useEffect(() => {
    if (!picking) return;
    const done = () => setPicking(false);
    const timer = window.setTimeout(done, 60_000);
    window.addEventListener("focus", done);
    return () => { window.clearTimeout(timer); window.removeEventListener("focus", done); };
  }, [picking]);
  const reload = useCallback(() => loadAIFolders().then(setFolders), []);
  useEffect(() => { void reload(); }, [reload]);
  const usable = Boolean(folders && (folders.native || folders.bash));

  const open = useCallback(async (path: string, list: AIFolders | null) => {
    if (!list) return;
    if (!list.native && !list.bash) {
      toast(t("ide.openFailed"), t("ide.localNoBash"));
      return;
    }
    let seen = false;
    try { seen = localStorage.getItem(noticeKey) === "1"; } catch { /* no storage */ }
    if (!seen) {
      if (!(await confirm(t("aiWorkspace.noticeText"), { title: t("aiWorkspace.noticeTitle"), confirmLabel: t("aiWorkspace.noticeOk") }))) return;
      try { localStorage.setItem(noticeKey, "1"); } catch { /* no storage */ }
    }
    setOpening(path);
    try {
      const response = await v8Api.call<{ workspace?: unknown }>("POST", "/api/v8/ai/workspaces/local", { deviceId: list.deviceId, path });
      const workspace = parseWorkspace(response.workspace);
      if (!workspace) throw new Error(t("ide.openFailed"));
      onOpened({ ...workspace, deviceId: workspace.deviceId || list.deviceId });
    } catch (error) {
      toast(t("ide.openFailed"), errorMessage(error, t));
    } finally {
      setOpening("");
    }
  }, [confirm, onOpened, t, toast]);

  useNativeEvent("aiFolders", (event) => {
    setPicking(false);
    if (typeof event.error === "string" && event.error) toast(t("ide.openFailed"), event.error);
    void loadAIFolders().then((list) => {
      setFolders(list);
      // A folder just added opens at once.
      if (adding.current && typeof event.added === "string" && event.added) void open(event.added, list);
      adding.current = false;
    });
  });

  async function remove(id: string, path: string) {
    if (!(await confirm(t("ide.localRemoveConfirm", { path }), { confirmLabel: t("ide.localRemove") }))) return;
    desktopPost({ t: "aiFolderRemove", id });
    onRemoved(path);
  }

  return (
    <section className="rounded-xl border bg-card p-4" data-testid="ide-local">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="flex flex-1 items-center gap-2 text-base font-semibold"><Monitor className="h-4 w-4 text-primary" />{t("ide.local")}</h2>
        <Button size="sm" loading={picking} loadingLabel={t("ide.localPicking")} onClick={() => { adding.current = true; setPicking(true); desktopPost({ t: "aiFolderAdd", name: "ide" }); }} data-testid="ide-local-add"><FolderPlus className="h-3.5 w-3.5" />{t("ide.localAdd")}</Button>
      </div>
      <p className="mt-1 text-xs text-muted-foreground">{t("ide.localHint")}</p>
      {folders && !usable && <p className="mt-2 rounded-md border border-warning/30 bg-warning/10 px-3 py-2 text-xs text-warning" role="status">{t("ide.localNoBash")}</p>}
      {!folders ? null : folders.folders.length === 0 ? (
        <p className="mt-2 text-sm text-muted-foreground">{t("ide.localNone")}</p>
      ) : (
        <ul className="mt-2 divide-y divide-border/60">
          {folders.folders.map((folder) => (
            <li key={folder.id || folder.path} className="group flex items-center gap-1">
              <PlainButton type="button" className="flex min-w-0 flex-1 items-center gap-3 rounded-md px-2 py-2 text-left hover:bg-muted" disabled={Boolean(opening) || !usable} onClick={() => void open(folder.path, folders)} title={folder.path}>
                {opening === folder.path ? <Loader2 className="h-4 w-4 shrink-0 animate-spin" /> : <FolderOpen className="h-4 w-4 shrink-0 text-primary/70" />}
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium">{folderLabel(folder.path)}</span>
                  <span className="block truncate font-mono text-xs text-muted-foreground">{folder.path}</span>
                </span>
              </PlainButton>
              {folder.id && <Button size="icon" variant="ghost" className="h-7 w-7 shrink-0 opacity-60 group-hover:opacity-100" aria-label={t("ide.localRemove")} title={t("ide.localRemove")} onClick={() => void remove(folder.id, folder.path)}><X className="h-3.5 w-3.5" /></Button>}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
