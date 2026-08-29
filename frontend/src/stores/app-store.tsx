import { createContext, useCallback, useContext, useMemo, useState, useEffect, type ReactNode } from "react";
import { appPath, appRelativePath } from "@/app/routes";

const HOST_STORAGE_KEY = "server-panel-selected-host";
const HOST_SECTIONS = new Set(["monitor", "terminal", "files", "transfers", "services", "processes", "ports", "software", "cron", "network", "docker", "compose", "websites", "database", "backups", "diagnostic"]);

export interface HostContextResetDetail { previousHostId: string; currentHostId: string; }
export interface SetHostOptions { syncUrl?: boolean; }
interface AppStoreValue {
  selectedHostId: string;
  setSelectedHostId: (hostId: string, options?: SetHostOptions) => void;
}

const AppStoreContext = createContext<AppStoreValue | null>(null);

export function AppStoreProvider({ children }: { children: ReactNode }) {
  const [selectedHostId, setSelectedHostIdState] = useState(() => readHostFromLocation());
  const setSelectedHostId = useCallback((hostId: string, options: SetHostOptions = {}) => {
    setSelectedHostIdState((previousHostId) => {
      if (previousHostId === hostId) return previousHostId;
      if (typeof window !== "undefined") {
        if (hostId) window.localStorage.setItem(HOST_STORAGE_KEY, hostId);
        else window.localStorage.removeItem(HOST_STORAGE_KEY);
        window.dispatchEvent(new CustomEvent<HostContextResetDetail>("server-panel:host-context-reset", { detail: { previousHostId, currentHostId: hostId } }));
        if (options.syncUrl !== false) syncHostUrl(hostId);
      }
      return hostId;
    });
  }, []);
  const value = useMemo(() => ({ selectedHostId, setSelectedHostId }), [selectedHostId, setSelectedHostId]);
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
  if (pathMatch?.[1]) return decodeURIComponent(pathMatch[1]);
  const queryHost = new URLSearchParams(window.location.search).get("hostId");
  return queryHost || window.localStorage.getItem(HOST_STORAGE_KEY) || "";
}

function syncHostUrl(hostId: string) {
  if (typeof window === "undefined" || !hostId) return;
  const relative = appRelativePath(window.location.pathname);
  const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
  const globalSection = relative.match(/^\/([^/]+)$/);
  const section = workspaceMatch?.[1] || (globalSection && HOST_SECTIONS.has(globalSection[1]) ? globalSection[1] : "overview");
  const nextRelative = `/hosts/${encodeURIComponent(hostId)}/${section}`;
  const nextPath = appPath(nextRelative);
  if (window.location.pathname === nextPath) return;
  window.history.pushState({}, "", nextPath);
  window.dispatchEvent(new CustomEvent<{ path: string }>("server-panel:navigate", { detail: { path: nextPath } }));
}
