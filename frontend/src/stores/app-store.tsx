import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  useEffect,
  useRef,
  type ReactNode,
} from "react";
import { appPath, appRelativePath } from "@/app/routes";
import { coreApi } from "@/api/core";

const HOST_STORAGE_KEY = "server-panel-selected-host";
const HOST_SECTIONS = new Set([
  "monitor",
  "terminal",
  "files",
  "transfers",
  "services",
  "processes",
  "ports",
  "software",
  "cron",
  "network",
  "docker",
  "compose",
  "websites",
  "database",
  "backups",
  "diagnostic",
]);

export interface HostContextResetDetail {
  previousHostId: string;
  currentHostId: string;
  status?: number;
}
export interface SetHostOptions {
  syncUrl?: boolean;
}
export interface InvalidateHostOptions {
  status?: number;
}
export function reconcileHostSelection(
  selectedHostId: string,
  accessibleHostIds: readonly string[],
) {
  if (selectedHostId && accessibleHostIds.includes(selectedHostId))
    return selectedHostId;
  return accessibleHostIds[0] || "";
}
interface AppStoreValue {
  selectedHostId: string;
  setSelectedHostId: (hostId: string, options?: SetHostOptions) => void;
  invalidateSelectedHost: (
    hostId: string,
    options?: InvalidateHostOptions,
  ) => void;
}

const AppStoreContext = createContext<AppStoreValue | null>(null);

export function AppStoreProvider({ children }: { children: ReactNode }) {
  const [selectedHostId, setSelectedHostIdState] = useState(() =>
    readHostFromLocation(),
  );
  const selectionRequestRef = useRef(0);
  const syncSelectedHost = useCallback((hostId: string) => {
    if (typeof window === "undefined") return;
    const requestID = ++selectionRequestRef.current;
    void Promise.resolve()
      .then(() => coreApi.setSelectedHost(hostId))
      .catch((error: { status?: unknown }) => {
        if (requestID !== selectionRequestRef.current) return;
        const status = Number(error?.status) || undefined;
        if (status === 403 || status === 404) {
          window.dispatchEvent(
            new CustomEvent("server-panel:host-access-error", {
              detail: { hostId, status },
            }),
          );
          return;
        }
        window.dispatchEvent(
          new CustomEvent("server-panel:host-selection-sync-error", {
            detail: { hostId, status },
          }),
        );
      });
  }, []);
  const setSelectedHostId = useCallback(
    (hostId: string, options: SetHostOptions = {}) => {
      const normalizedHostId = String(hostId || "");
      if (selectedHostId === normalizedHostId) return;
      setSelectedHostIdState(normalizedHostId);
      if (typeof window !== "undefined") {
        if (normalizedHostId)
          window.localStorage.setItem(HOST_STORAGE_KEY, normalizedHostId);
        else window.localStorage.removeItem(HOST_STORAGE_KEY);
        window.dispatchEvent(
          new CustomEvent<HostContextResetDetail>(
            "server-panel:host-context-reset",
            {
              detail: {
                previousHostId: selectedHostId,
                currentHostId: normalizedHostId,
              },
            },
          ),
        );
        if (options.syncUrl !== false) syncHostUrl(normalizedHostId);
      }
      syncSelectedHost(normalizedHostId);
    },
    [selectedHostId, syncSelectedHost],
  );
  const invalidateSelectedHost = useCallback(
    (hostId: string, options: InvalidateHostOptions = {}) => {
      if (!hostId || selectedHostId !== hostId) return;
      setSelectedHostIdState("");
      if (typeof window !== "undefined") {
        window.localStorage.removeItem(HOST_STORAGE_KEY);
        window.dispatchEvent(
          new CustomEvent<HostContextResetDetail>(
            "server-panel:host-context-reset",
            {
              detail: {
                previousHostId: selectedHostId,
                currentHostId: "",
                status: options.status,
              },
            },
          ),
        );
        window.dispatchEvent(
          new CustomEvent("server-panel:host-invalid", {
            detail: { hostId, status: options.status || 404 },
          }),
        );
        syncHostUrl("");
      }
      syncSelectedHost("");
    },
    [selectedHostId, syncSelectedHost],
  );
  useEffect(() => {
    syncSelectedHost(selectedHostId);
    // The initial URL/localStorage selection must be made authoritative in the
    // server session before any Direct SSH or Agent stream is opened.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    const listener = (event: Event) => {
      const hostId = String(
        (event as CustomEvent<{ hostId?: string }>).detail?.hostId || "",
      );
      if (hostId)
        invalidateSelectedHost(hostId, {
          status:
            Number(
              (event as CustomEvent<{ status?: number }>).detail?.status,
            ) || undefined,
        });
    };
    window.addEventListener("server-panel:host-access-error", listener);
    return () =>
      window.removeEventListener("server-panel:host-access-error", listener);
  }, [invalidateSelectedHost]);
  const value = useMemo(
    () => ({ selectedHostId, setSelectedHostId, invalidateSelectedHost }),
    [selectedHostId, setSelectedHostId, invalidateSelectedHost],
  );
  return (
    <AppStoreContext.Provider value={value}>
      {children}
    </AppStoreContext.Provider>
  );
}

export function useAppStore() {
  const value = useContext(AppStoreContext);
  if (!value)
    throw new Error("useAppStore must be used inside AppStoreProvider");
  return value;
}

export function useHostContextReset(
  handler: (detail: HostContextResetDetail) => void,
) {
  useEffect(() => {
    const listener = (event: Event) =>
      handler((event as CustomEvent<HostContextResetDetail>).detail);
    window.addEventListener("server-panel:host-context-reset", listener);
    return () =>
      window.removeEventListener("server-panel:host-context-reset", listener);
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
  if (typeof window === "undefined") return;
  const relative = appRelativePath(window.location.pathname);
  if (!hostId) {
    const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
    const nextPath = workspaceMatch ? appPath("/") : window.location.pathname;
    const url = new URL(window.location.href);
    url.pathname = nextPath;
    url.searchParams.delete("hostId");
    if (url.href !== window.location.href) {
      window.history.replaceState({}, "", url.href);
      window.dispatchEvent(
        new CustomEvent<{ path: string }>("server-panel:navigate", {
          detail: { path: url.pathname + url.search },
        }),
      );
    }
    return;
  }
  const workspaceMatch = relative.match(/^\/hosts\/[^/]+(?:\/([^/]+))?/);
  const globalSection = relative.match(/^\/([^/]+)$/);
  const section =
    workspaceMatch?.[1] ||
    (globalSection && HOST_SECTIONS.has(globalSection[1])
      ? globalSection[1]
      : "overview");
  const nextRelative = `/hosts/${encodeURIComponent(hostId)}/${section}`;
  const nextPath = appPath(nextRelative);
  if (window.location.pathname === nextPath) return;
  window.history.pushState({}, "", nextPath);
  window.dispatchEvent(
    new CustomEvent<{ path: string }>("server-panel:navigate", {
      detail: { path: nextPath },
    }),
  );
}
