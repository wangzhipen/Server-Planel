import { requestWorkspaceLeave } from "@/lib/workspace-leave";
import { createContext, useCallback, useContext, useMemo, useState, useEffect, type ReactNode } from "react";
import { appPath, appRelativePath } from "@/app/routes";

const HOST_STORAGE_KEY = "server-panel-selected-host";
const HOST_SECTIONS = new Set(["monitor", "terminal", "files", "transfers", "services", "accounts", "processes", "ports", "software", "cron", "network", "storage", "docker", "compose", "websites", "database", "backups", "diagnostic", "remote-desktop"]);
const GLOBAL_HOST_CONTEXT_ROUTES = new Set(["remote-desktop", "vmlab", "apps", "settings", "ai"]);

export interface HostContextResetDetail { previousHostId: string; currentHostId: string; status?: number; }
export interface SetHostOptions { syncUrl?: boolean; }
export interface InvalidateHostOptions { status?: number; }
/** Keeps a selection the user can still reach; otherwise the preferred host
 * (an online one) or the first. */
export function reconcileHostSelection(selectedHostId: string, accessibleHostIds: readonly string[], preferredHostId = "") {
  if (selectedHostId && accessibleHostIds.includes(selectedHostId)) return selectedHostId;
  if (preferredHostId && accessibleHostIds.includes(preferredHostId)) return preferredHostId;
  return accessibleHostIds[0] || "";
}
export function resolveRequestedHostRoute(
  requestedHostId: string,
  accessibleHostIds: readonly string[],
  probeLoading: boolean,
  probedHostId: string,
  probeStatus: number | undefined,
): "none" | "loading" | "accessible" | "denied" | "missing" {
  if (!requestedHostId) return "none";
  if (accessibleHostIds.includes(requestedHostId) || probedHostId === requestedHostId) return "accessible";
  if (probeLoading) return "loading";
  return probeStatus === 403 ? "denied" : "missing";
}
interface AppStoreValue {
  selectedHostId: string;
  setSelectedHostId: (hostId: string, options?: SetHostOptions) => void;
  invalidateSelectedHost: (hostId: string, options?: InvalidateHostOptions) => void;
}

const AppStoreContext = createContext<AppStoreValue | null>(null);

export function AppStoreProvider({ children }: { children: ReactNode }) {
  const [selectedHostId, setSelectedHostIdState] = useState(() => readHostFromLocation());
  const setSelectedHostId = useCallback((hostId: string, options: SetHostOptions = {}) => {
    const apply = () => setSelectedHostIdState((previousHostId) => {
      if (previousHostId === hostId) return previousHostId;
      if (typeof window !== "undefined") {
        if (hostId) window.localStorage.setItem(HOST_STORAGE_KEY, hostId);
        else window.localStorage.removeItem(HOST_STORAGE_KEY);
        window.dispatchEvent(new CustomEvent<HostContextResetDetail>("server-panel:host-context-reset", { detail: { previousHostId, currentHostId: hostId } }));
        if (options.syncUrl !== false) syncHostUrl(hostId);
      }
      return hostId;
    });
    if (options.syncUrl !== false && typeof window !== "undefined") requestWorkspaceLeave(window.location.pathname + window.location.search, apply);
    else apply();
  }, []);
  const invalidateSelectedHost = useCallback((hostId: string, options: InvalidateHostOptions = {}) => {
    setSelectedHostIdState((previousHostId) => {
      if (!hostId || previousHostId !== hostId) return previousHostId;
      if (typeof window !== "undefined") {
        window.localStorage.removeItem(HOST_STORAGE_KEY);
        window.dispatchEvent(new CustomEvent<HostContextResetDetail>("server-panel:host-context-reset", { detail: { previousHostId, currentHostId: "", status: options.status } }));
        window.dispatchEvent(new CustomEvent("server-panel:host-invalid", { detail: { hostId, status: options.status || 404 } }));
        syncHostUrl("");
      }
      return "";
    });
  }, []);
  useEffect(() => {
    const listener = (event: Event) => {
      const hostId = String((event as CustomEvent<{ hostId?: string }>).detail?.hostId || "");
      if (hostId) invalidateSelectedHost(hostId, { status: Number((event as CustomEvent<{ status?: number }>).detail?.status) || undefined });
    };
    window.addEventListener("server-panel:host-access-error", listener);
    return () => window.removeEventListener("server-panel:host-access-error", listener);
  }, [invalidateSelectedHost]);
  const value = useMemo(() => ({ selectedHostId, setSelectedHostId, invalidateSelectedHost }), [selectedHostId, setSelectedHostId, invalidateSelectedHost]);
  return <AppStoreContext.Provider value={value}>{children}</AppStoreContext.Provider>;
}

export function useAppStore() {
  const value = useContext(AppStoreContext);
  if (!value) throw new Error("useAppStore must be used inside AppStoreProvider");
  return value;
}

export function useHostContextReset(handler: (detail: HostContextResetDetail) => void) {
  useEffect(() => {
    const listener = (event: Event) => handler((event as CustomEvent<HostContextResetDetail>).detail);
    window.addEventListener("server-panel:host-context-reset", listener);
    return () => window.removeEventListener("server-panel:host-context-reset", listener);
  }, [handler]);
}

function readHostFromLocation() {
  if (typeof window === "undefined") return "";
  const relative = appRelativePath(window.location.pathname);
  const pathMatch = relative.match(/^\/hosts\/([^/]+)/);
  if (pathMatch?.[1]) {
    try {
      return decodeURIComponent(pathMatch[1]);
    } catch {
      return pathMatch[1];
    }
  }
  const queryHost = new URLSearchParams(window.location.search).get("hostId");
  return queryHost || window.localStorage.getItem(HOST_STORAGE_KEY) || "";
}

function syncHostUrl(hostId: string) {
  if (typeof window === "undefined") return;
  const relative = appRelativePath(window.location.pathname);
  if (!hostId) {
    const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
    const nextPath = workspaceMatch ? appPath("/") : window.location.pathname;
    const url = new URL(window.location.href);
    url.pathname = nextPath;
    url.searchParams.delete("hostId");
    if (url.href !== window.location.href) {
      window.history.replaceState(window.history.state, "", url.href);
      window.dispatchEvent(new CustomEvent<{ path: string }>("server-panel:navigate", { detail: { path: url.pathname + url.search } }));
    }
    return;
  }
  const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
  const globalSection = relative.match(/^\/([^/]+)$/);
  // These global product routes carry host context without becoming workspace
  // pages. Converting them to /hosts/:id/overview would unmount their UI.
  if (!workspaceMatch && preservesGlobalHostContextRoute(window.location.pathname)) {
    const url = new URL(window.location.href);
    url.searchParams.set("hostId", hostId);
    if (url.href !== window.location.href) {
      window.history.replaceState(window.history.state, "", url.href);
      window.dispatchEvent(new CustomEvent<{ path: string }>("server-panel:navigate", { detail: { path: url.pathname + url.search } }));
    }
    return;
  }
  const section = workspaceMatch?.[1] || (globalSection && HOST_SECTIONS.has(globalSection[1]) ? globalSection[1] : "overview");
  const nextRelative = `/hosts/${encodeURIComponent(hostId)}/${section}`;
  const nextPath = appPath(nextRelative);
  if (window.location.pathname === nextPath) return;
  window.history.pushState({ panelPosition: (window.history.state?.panelPosition || 0) + 1 }, "", nextPath);
  window.dispatchEvent(new CustomEvent<{ path: string }>("server-panel:navigate", { detail: { path: nextPath } }));
}

export function preservesGlobalHostContextRoute(pathname: string) {
  const relative = appRelativePath(pathname);
  const globalSection = relative.match(/^\/([^/]+)$/);
  // The application centre keeps its tab (/apps/containers, /apps/compose…).
  return relative.startsWith("/settings/") || relative.startsWith("/apps/") || Boolean(globalSection && GLOBAL_HOST_CONTEXT_ROUTES.has(globalSection[1]));
}
