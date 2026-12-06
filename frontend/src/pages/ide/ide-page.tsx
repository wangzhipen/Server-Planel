// The code editor (IDE): its own section of the panel. A person opens a
// project folder on a Linux host (or, in the Windows client, on this
// computer) and edits, searches, runs and configures it, with the assistant
// working in the same folder. The last project opens again by itself.
import "@/i18n/pages/ide";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Clock, FolderOpen, FolderPlus, Loader2, Monitor, Server } from "lucide-react";
import { v8Api, type V8Host } from "@/api/v8";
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
import { folderLabel, lastWorkspace, parseWorkspace, parseWorkspaces, rememberWorkspace, type IDEWorkspace } from "@/lib/ide";

const IDEWorkbench = lazy(() => import("@/pages/ide/ide-workbench").then((module) => ({ default: module.IDEWorkbench })));

const noticeKey = "sp.ai.localNoticeSeen";

export function IDEPage() {
  const { t } = useI18n();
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

  // The last project opens again by itself, once.
  useEffect(() => {
    if (tried.current || workspace || !recent.data) return;
    tried.current = true;
    const last = lastWorkspace();
    const found = last ? workspaces.find((item) => item.id === last) : undefined;
    if (found) setWorkspace(found);
  }, [recent.data, workspaces, workspace]);

  const placeOf = (item: IDEWorkspace) => (item.deviceId || item.backend === "client" ? t("ide.thisComputer") : hostNames.get(item.hostId) || item.hostId);

  if (workspace) {
    return (
      <div className="flex h-[calc(var(--panel-viewport-height,100dvh)-9rem)] min-h-[28rem] flex-col md:h-full" data-testid="ide-page">
        <Suspense fallback={<LoadingState label={t("ide.loading")} />}>
          <IDEWorkbench key={workspace.id} workspace={workspace} place={placeOf(workspace)} onSwitch={() => choose(null)} />
        </Suspense>
      </div>
    );
  }
  return (
    <div className="mx-auto grid max-w-3xl gap-4 py-4" data-testid="ide-page">
      <OpenForm hosts={hosts.data?.hosts || []} hostsLoading={hosts.loading} onOpened={choose} />
      {isDesktop() && <LocalFolders onOpened={choose} />}
      <section className="rounded-xl border bg-card p-4">
        <h2 className="mb-2 flex items-center gap-2 text-sm font-semibold"><Clock className="h-4 w-4 text-muted-foreground" />{t("ide.recent")}</h2>
        {recent.loading && !recent.data ? (
          <LoadingState />
        ) : workspaces.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("ide.recentNone")}</p>
        ) : (
          <ul className="divide-y divide-border/60" data-testid="ide-recent">
            {workspaces.slice(0, 12).map((item) => (
              <li key={item.id}>
                <PlainButton type="button" className="flex w-full items-center gap-3 rounded-md px-2 py-2 text-left hover:bg-muted" onClick={() => choose(item)}>
                  {item.deviceId || item.backend === "client" ? <Monitor className="h-4 w-4 shrink-0 text-muted-foreground" /> : <Server className="h-4 w-4 shrink-0 text-muted-foreground" />}
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-medium">{folderLabel(item.root)}</span>
                    <span className="block truncate font-mono text-xs text-muted-foreground">{placeOf(item)} · {item.root}</span>
                  </span>
                </PlainButton>
              </li>
            ))}
          </ul>
        )}
      </section>
    </div>
  );
}

function OpenForm({ hosts, hostsLoading, onOpened }: { hosts: V8Host[]; hostsLoading: boolean; onOpened: (workspace: IDEWorkspace) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const linux = useMemo(() => hosts.filter((host) => host.enabled !== false && !/windows/i.test(host.os || "")), [hosts]);
  const [hostId, setHostId] = useState("");
  const [root, setRoot] = useState("");
  const [opening, setOpening] = useState(false);
  const chosen = hostId && linux.some((host) => host.id === hostId) ? hostId : linux[0]?.id || "";

  async function open() {
    if (!chosen || !root.trim()) return;
    setOpening(true);
    try {
      const response = await v8Api.call<{ workspace?: unknown }>("POST", "/api/v8/ide/workspaces", { hostId: chosen, root: root.trim() });
      const workspace = parseWorkspace(response.workspace);
      if (!workspace) throw new Error(t("ide.openFailed"));
      onOpened(workspace);
    } catch (error) {
      toast(t("ide.openFailed"), errorMessage(error, t));
    } finally {
      setOpening(false);
    }
  }

  return (
    <section className="rounded-xl border bg-card p-4">
      <h1 className="flex items-center gap-2 text-base font-semibold"><FolderOpen className="h-4 w-4 text-primary" />{t("ide.openTitle")}</h1>
      <p className="mt-1 text-sm text-muted-foreground">{t("ide.openHint")}</p>
      <form className="mt-3 grid gap-3 sm:grid-cols-[12rem_1fr_auto] sm:items-end" onSubmit={(event) => { event.preventDefault(); void open(); }}>
        <label className="grid gap-1 text-xs font-medium">
          {t("ide.host")}
          <Select value={chosen} onChange={(event) => setHostId(event.target.value)} disabled={hostsLoading || linux.length === 0} data-testid="ide-host">
            {linux.length === 0 ? <option value="">{hostsLoading ? t("ide.loading") : t("ide.noHosts")}</option> : linux.map((host) => <option key={host.id} value={host.id}>{host.name || host.address}</option>)}
          </Select>
        </label>
        <label className="grid gap-1 text-xs font-medium">
          {t("ide.path")}
          <Input value={root} onChange={(event) => setRoot(event.target.value)} placeholder="/srv/app" spellCheck={false} className="font-mono" data-testid="ide-root" />
        </label>
        <Button type="submit" loading={opening} disabled={!chosen || !root.trim()}>{opening ? t("ide.opening") : t("ide.open")}</Button>
      </form>
      <p className="mt-2 text-xs text-muted-foreground">{t("ide.pathHint")} · {t("ide.readOnlyNote")}</p>
      <p className="mt-1 text-xs text-muted-foreground">{t("ide.systemNote")}</p>
    </section>
  );
}

/** The client's own folders (Git Bash runs the commands). */
function LocalFolders({ onOpened }: { onOpened: (workspace: IDEWorkspace) => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [folders, setFolders] = useState<AIFolders | null>(null);
  const [opening, setOpening] = useState("");
  const adding = useRef(false);
  const reload = useCallback(() => loadAIFolders().then(setFolders), []);
  useEffect(() => { void reload(); }, [reload]);

  const open = useCallback(async (path: string, list: AIFolders | null) => {
    if (!list) return;
    if (!list.bash) {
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
    if (typeof event.error === "string" && event.error) toast(t("ide.openFailed"), event.error);
    void loadAIFolders().then((list) => {
      setFolders(list);
      if (adding.current && typeof event.added === "string" && event.added) void open(event.added, list);
      adding.current = false;
    });
  });

  return (
    <section className="rounded-xl border bg-card p-4">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        <h2 className="flex flex-1 items-center gap-2 text-sm font-semibold"><Monitor className="h-4 w-4 text-muted-foreground" />{t("ide.local")}</h2>
        <Button size="sm" variant="outline" onClick={() => { adding.current = true; desktopPost({ t: "aiFolderAdd" }); }}><FolderPlus className="h-3.5 w-3.5" />{t("ide.localAdd")}</Button>
      </div>
      <p className="mt-1 text-xs text-muted-foreground">{t("ide.localHint")}</p>
      {!folders ? null : folders.folders.length === 0 ? (
        <p className="mt-2 text-sm text-muted-foreground">{t("ide.localNone")}</p>
      ) : (
        <ul className="mt-2 divide-y divide-border/60">
          {folders.folders.map((folder) => (
            <li key={folder.id || folder.path}>
              <PlainButton type="button" className="flex w-full items-center gap-3 rounded-md px-2 py-2 text-left hover:bg-muted" disabled={Boolean(opening)} onClick={() => void open(folder.path, folders)}>
                {opening === folder.path ? <Loader2 className="h-4 w-4 shrink-0 animate-spin" /> : <FolderOpen className="h-4 w-4 shrink-0 text-muted-foreground" />}
                <span className="min-w-0 flex-1 truncate font-mono text-xs">{folder.path}</span>
              </PlainButton>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}
