// Shared workbench types, host status helpers, and the host resource tree.
// Both the Web WorkbenchLayout and the Desktop MainLayout import from here so
// the desktop build does not depend back on the aliased web layout module.
import { useEffect, useState, type ReactNode } from "react";
import { ChevronDown, ChevronLeft, FolderTree, Plus, Search } from "lucide-react";
import { APP_ROUTES, appRelativePath, hostIdFromPath, type RouteKey } from "@/app/routes";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { translate, useI18n } from "@/i18n";
import { statusLabel } from "@/i18n/status";
import { moduleSectionOf } from "@/layouts/host-module-section";
import { readHostStatus } from "@/lib/host-availability";
import { useAppStore } from "@/stores/app-store";
import type { V8Host } from "@/api/v8";
import { hostModuleLabel, isHostModuleVisible, isWindowsHost } from "@/pages/host-workspace/workspace-tabs";
import "@/i18n/pages/host-workspace";
import "@/i18n/pages/workbench-layout";

export const workspaceModules: Array<{ section: string; route: RouteKey }> = [
  { section: "overview", route: "hosts" },
  { section: "monitoring", route: "monitor" },
  { section: "terminal", route: "terminal" },
  { section: "files", route: "files" },
  { section: "remote-desktop", route: "desktop" },
  { section: "services", route: "services" },
  { section: "accounts", route: "accounts" },
  { section: "processes", route: "processes" },
  { section: "cron", route: "cron" },
  { section: "ports", route: "ports" },
  { section: "network", route: "network" },
  { section: "storage", route: "storage" },
  { section: "software", route: "software" },
  { section: "docker", route: "docker" },
  { section: "websites", route: "websites" },
  { section: "database", route: "database" },
  { section: "backups", route: "backups" },
];

const routeByKey = new Map(APP_ROUTES.map((route) => [route.key, route]));

export interface WorkbenchTab {
  path: string;
  route: RouteKey;
  title: string;
  hostId?: string;
  content: ReactNode;
}

export function pathHostId(path: string) {
  const relative = appRelativePath(path).split("?", 1)[0];
  const match = relative.match(/^\/hosts\/([^/]+)/);
  return match?.[1] ? decodeURIComponent(match[1]) : hostIdFromPath(path);
}

export function hostStatus(host: V8Host, workspace?: { agent?: { status?: string }; connection?: { status?: string; enabled?: boolean } }) {
  const raw = String(readHostStatus(workspace?.connection) || workspace?.agent?.status || (host.enabled ? "unknown" : "disabled")).toLowerCase();
  if (["online", "ready", "connected", "active"].includes(raw)) return "online";
  if (["offline", "disconnected", "unreachable"].includes(raw)) return "offline";
  return raw;
}

export function connectionLabel(value: string, t: (key: string) => string) {
  if (value === "online") return statusLabel("online", t);
  if (value === "offline" || value === "disabled") return statusLabel(value, t);
  if (value === "checking") return translate("workbenchLayout.checking");
  if (value === "connecting") return translate("workbenchLayout.connecting");
  if (value === "degraded") return translate("workbenchLayout.degraded");
  if (value === "auth_failed") return translate("workbenchLayout.authenticationFailed");
  if (value === "host_key_failed") return translate("workbenchLayout.hostKeyMismatch");
  if (value === "timeout") return translate("workbenchLayout.timedOut");
  if (value === "permission_denied") return translate("workbenchLayout.accessDenied");
  return statusLabel(value, t);
}

export function HostResourceTree({
  hosts,
  activeHostId,
  activeHostStatus,
  activeHostCapabilities,
  hostStatuses,
  activePath,
  query,
  loading,
  error,
  onQuery,
  onRetry,
  onOpen,
  onCollapse,
}: {
  hosts: V8Host[];
  activeHostId: string;
  activeHostStatus: string;
  activeHostCapabilities?: readonly string[];
  /** Every host's status from the fleet overview, by host ID. */
  hostStatuses: Record<string, string>;
  activePath: string;
  query: string;
  loading: boolean;
  error?: Error;
  onQuery: (value: string) => void;
  onRetry: () => void;
  onOpen: (path: string) => void;
  onCollapse: () => void;
}) {
  const { t } = useI18n();
  const { setSelectedHostId } = useAppStore();
  const [expanded, setExpanded] = useState<Set<string>>(() => new Set(activeHostId ? [activeHostId] : []));
  useEffect(() => {
    if (activeHostId) setExpanded((current) => new Set(current).add(activeHostId));
  }, [activeHostId]);
  const needle = query.trim().toLowerCase();
  const visibleHosts = hosts.filter((host) => `${host.name || ""} ${host.address || ""} ${host.id}`.toLowerCase().includes(needle) || workspaceModules.some((module) => { const item = routeByKey.get(module.route); return `${module.section} ${item ? t(item.labelKey) : ""}`.toLowerCase().includes(needle); }));
  const openHost = (hostId: string, section: string) => {
    setSelectedHostId(hostId, { syncUrl: false });
    onOpen(`/hosts/${encodeURIComponent(hostId)}/${section}`);
  };
  return (
    <div data-testid="workbench-host-tree" className="flex h-full min-h-0 flex-col">
      <div className="flex h-[3.75rem] shrink-0 items-center justify-between border-b border-border/70 px-3">
        <div className="flex min-w-0 items-center gap-2.5 text-body-sm font-semibold"><span className="grid h-7 w-7 place-items-center rounded-lg bg-accent text-accent-foreground"><FolderTree className="h-4 w-4" /></span><span className="truncate">{translate("workbenchLayout.hostResources")}</span></div>
        <Button size="icon" variant="ghost" className="h-7 w-7" aria-label={translate("workbenchLayout.collapseHostTree")} title={translate("workbenchLayout.collapseHostTree")} onClick={onCollapse}><ChevronLeft className="h-4 w-4" /></Button>
      </div>
      <label className="relative mx-3 mt-3 block">
        <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
        <Input value={query} onChange={(event) => onQuery(event.target.value)} placeholder={translate("workbenchLayout.searchHostsOrModules")} aria-label={translate("workbenchLayout.searchHostsOrModules")} className="h-9 w-full rounded-lg border bg-background/80 pl-8 pr-2 text-xs" />
      </label>
      <div className="min-h-0 flex-1 overflow-y-auto px-2 pb-3 pt-3">
        <p className="flex items-center justify-between px-2 pb-1.5 text-micro font-semibold tracking-wider text-muted-foreground"><span>{translate("workbenchLayout.hosts")}</span><span className="rounded-full bg-muted px-1.5 text-micro font-medium">{hosts.length}</span></p>
        {visibleHosts.map((host) => {
          const isExpanded = expanded.has(host.id) || Boolean(needle);
          const selected = activeHostId === host.id;
          const hostMatches = `${host.name || ""} ${host.address || ""} ${host.id}`.toLowerCase().includes(needle);
          const windows = isWindowsHost(host.os);
          const caps = host.id === activeHostId && host.connectionMode !== "direct" ? activeHostCapabilities : undefined;
          const orderedModules = windows
            ? workspaceModules
            : [...workspaceModules.filter((m) => m.section !== "remote-desktop"), ...workspaceModules.filter((m) => m.section === "remote-desktop")];
          const sections = orderedModules.filter((module) => {
            if (!isHostModuleVisible(module.section, { windows, agentCapabilities: caps })) return false;
            if (!needle || hostMatches) return true;
            const item = routeByKey.get(module.route);
            const label = item ? t(hostModuleLabel(module.section, item.labelKey, windows)) : "";
            return `${module.section} ${label}`.toLowerCase().includes(needle);
          });
          return <div key={host.id} data-workbench-host={host.id} className="mb-1">
            <div className={`group flex min-w-0 items-center rounded-lg transition-colors ${selected ? "bg-accent/80 shadow-[inset_0_0_0_1px_hsl(var(--primary)/0.18)]" : "hover:bg-muted/80"}`}>
              <PlainButton type="button" aria-label={`${isExpanded ? translate("workbenchLayout.collapse") : translate("workbenchLayout.expand")} ${host.name || host.address}`} aria-expanded={isExpanded} className="grid h-9 w-7 shrink-0 place-items-center text-muted-foreground" onClick={() => setExpanded((current) => { const next = new Set(current); next.has(host.id) ? next.delete(host.id) : next.add(host.id); return next; })}><ChevronDown className={`h-3.5 w-3.5 transition-transform ${isExpanded ? "" : "-rotate-90"}`} /></PlainButton>
              <PlainButton type="button" onClick={() => host.enabled ? openHost(host.id, "overview") : onOpen("/hosts")} title={`${host.name || host.address} · ${host.address}`} className="flex h-9 min-w-0 flex-1 items-center gap-2 text-left">
                <span className="status-dot" data-status={(() => { const value = hostStatus(host, { connection: { status: host.id === activeHostId ? activeHostStatus : hostStatuses[host.id] } }); return value === "online" ? "online" : value === "offline" ? "offline" : "unknown"; })()} />
                <span className="min-w-0 flex-1 truncate text-body-sm font-medium">{host.name || host.address}</span>
                <span className="max-w-20 truncate pr-2 text-micro text-muted-foreground">{host.id === activeHostId ? connectionLabel(activeHostStatus, t) : !host.enabled ? statusLabel("disabled", t) : hostStatuses[host.id] ? connectionLabel(hostStatus(host, { connection: { status: hostStatuses[host.id] } }), t) : translate("workbenchLayout.notChecked")}</span>
              </PlainButton>
            </div>
            {isExpanded && <div className="mb-1 ml-[1.1rem] mt-0.5 border-l border-border/80 pl-2">
              {sections.map((module) => {
                const item = routeByKey.get(module.route);
                if (!item) return null;
                const activeSec = appRelativePath(activePath).split("?", 1)[0].match(/^\/hosts\/[^/]+\/([^/]+)\/?$/)?.[1] || "";
                const isActive = pathHostId(activePath) === host.id && (activeSec === module.section || moduleSectionOf(activeSec) === module.section);
                const label = t(hostModuleLabel(module.section, item.labelKey, windows));
                const Icon = item.icon;
                return <PlainButton key={module.section} data-workbench-module={module.section} type="button" disabled={!host.enabled} title={host.enabled ? label : translate("workbenchLayout.hostIsDisabledRe")} aria-current={isActive ? "page" : undefined} onClick={() => openHost(host.id, module.section)} className={`relative flex h-8 w-full min-w-0 items-center gap-2.5 rounded-lg px-2 text-left text-xs transition-colors disabled:opacity-50 ${isActive ? "bg-primary/10 font-semibold text-primary before:absolute before:-left-[9px] before:top-1.5 before:h-5 before:w-[2px] before:rounded-full before:bg-primary" : "text-muted-foreground hover:bg-muted hover:text-foreground"}`}><Icon className="h-4 w-4 shrink-0" /><span className="truncate">{label}</span></PlainButton>;
              })}
            </div>}
          </div>;
        })}
        {loading && <p role="status" className="px-2 py-3 text-xs text-muted-foreground">{translate("workbenchLayout.loadingHosts")}</p>}
        {!loading && error && <div role="alert" className="mx-1 rounded-md border border-destructive/30 bg-destructive/5 p-2 text-xs"><p className="text-destructive">{translate("workbenchLayout.failedToLoadHosts", { message: error.message })}</p><PlainButton type="button" className="mt-1 text-primary underline" onClick={onRetry}>{translate("workbenchLayout.retry")}</PlainButton></div>}
        {!loading && !error && hosts.length === 0 && <p className="px-2 py-3 text-xs text-muted-foreground">{translate("workbenchLayout.noHostsYet")}<PlainButton className="ml-1 text-primary underline" onClick={() => onOpen("/hosts")}>{translate("workbenchLayout.addHost")}</PlainButton></p>}
        {!loading && !error && hosts.length > 0 && visibleHosts.length === 0 && <p className="px-2 py-3 text-xs text-muted-foreground">{translate("workbenchLayout.noMatchingHostsOr")}</p>}
        {!!hosts.length && <PlainButton type="button" onClick={() => onOpen("/hosts")} className="mt-1.5 flex h-9 w-full items-center gap-2 rounded-lg border border-dashed border-border px-2 text-xs text-muted-foreground transition-colors hover:border-primary/50 hover:bg-accent/50 hover:text-accent-foreground"><Plus className="h-4 w-4" />{translate("workbenchLayout.addOrManageHosts")}</PlainButton>}
      </div>
    </div>
  );
}
