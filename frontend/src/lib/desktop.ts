// Running inside the Windows client. Its local gateway announces itself before
// any script runs (window.__SP_DESKTOP__); in a browser everything here is inert.

/** What the workbench lets the client's interface do with its tabs. */
export type DesktopActions = {
  activate(path: string): void;
  close(path: string): void;
  reorder(source: string, target: string): void;
  newTab(): void;
  toggleSplit(): void;
  splitWith(path: string): void;
  navigate(path: string): void;
  closeOthers(path: string): void;
  closeRight(path: string): void;
  copyLink(path: string): void;
  reopenClosed(): void;
  requestClose(): void;
};

declare global {
  interface Window {
    __SP_DESKTOP__?: {
      version: string;
      windowId: string;
      platform: string;
      session?: boolean;
      panel?: { id: string; name: string; url: string };
    };
  }
}

export function isDesktop() {
  return typeof window !== "undefined" && Boolean(window.__SP_DESKTOP__);
}

/**
 * The panel server's own origin. Inside the client the page runs on a local
 * address, which must not end up in anything handed to another machine: install
 * commands, MCP endpoints, status pages, copied links.
 */
export function panelOrigin() {
  return window.__SP_DESKTOP__?.panel?.url || window.location.origin;
}

export function desktopPost(message: Record<string, unknown>) {
  if (!isDesktop()) return;
  try {
    (window as unknown as { chrome?: { webview?: { postMessage(value: string): void } } }).chrome?.webview?.postMessage(JSON.stringify(message));
  } catch {
    /* The WebView is going away. */
  }
}

// Every open tab stays mounted, so this bounds what one window keeps alive.
export const DESKTOP_TAB_LIMIT = 12;

// Pages whose state would be lost by replacing them: navigating away from one
// opens a new tab instead.
const stickySections = new Set(["terminal", "files", "desktop", "remote-desktop", "ai", "compose"]);

export function isStickyPath(path: string) {
  const clean = path.split("?", 1)[0].replace(/\/+$/, "");
  return stickySections.has(clean.slice(clean.lastIndexOf("/") + 1));
}

/**
 * Where a page opens in the title bar's tabs. An open page is switched to;
 * otherwise it takes over the current tab the way a browser link does, unless
 * a new tab was asked for or the current page holds live work.
 */
export function openDesktopTab(paths: readonly string[], active: string, next: string, newTab: boolean) {
  if (paths.includes(next)) return [...paths];
  const index = paths.indexOf(active);
  if (index >= 0 && !newTab && !isStickyPath(active)) {
    const replaced = [...paths];
    replaced[index] = next;
    return replaced;
  }
  const opened = [...paths];
  opened.splice(index >= 0 ? index + 1 : opened.length, 0, next);
  if (opened.length <= DESKTOP_TAB_LIMIT) return opened;
  const evict = opened.findIndex((path) => path !== next && path !== active && !isStickyPath(path));
  if (evict >= 0) opened.splice(evict, 1);
  return opened;
}

function tabsKey() {
  return `server-panel-desktop-tabs:${window.__SP_DESKTOP__?.windowId || "main"}`;
}

/** Only the main window comes back with the tabs it had. */
export function loadDesktopTabs(): { paths: string[]; active: string } | null {
  if (!isDesktop() || window.__SP_DESKTOP__?.windowId !== "main") return null;
  try {
    const stored = JSON.parse(window.localStorage.getItem(tabsKey()) || "null") as { paths?: unknown; active?: unknown } | null;
    if (!stored || !Array.isArray(stored.paths)) return null;
    const paths = stored.paths.filter((path): path is string => typeof path === "string" && path.startsWith("/") && !path.startsWith("//")).slice(0, DESKTOP_TAB_LIMIT);
    if (!paths.length) return null;
    const active = typeof stored.active === "string" && paths.includes(stored.active) ? stored.active : paths[paths.length - 1];
    return { paths, active };
  } catch {
    return null;
  }
}

export function saveDesktopTabs(paths: readonly string[], active: string) {
  if (!isDesktop()) return;
  try {
    window.localStorage.setItem(tabsKey(), JSON.stringify({ paths, active }));
  } catch {
    /* A remembered layout is a convenience. */
  }
}
