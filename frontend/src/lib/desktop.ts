// Running inside the Windows client. Its local gateway announces itself before
// any script runs (window.__SP_DESKTOP__); in a browser everything here is inert.

/** What the workbench lets the client's interface do with its tabs. */
export type DesktopActions = {
  activate(path: string): void;
  close(path: string): void;
  reorder(source: string, target: string): void;
  newTab(toggle?: boolean): void;
  toggleSplit(): void;
  splitWith(path: string): void;
  navigate(path: string): void;
  openTab(path: string): void;
  closeOthers(path: string): void;
  closeRight(path: string): void;
  copyLink(path: string): void;
  reopenClosed(): void;
  /** Replaces the open tabs with a saved set, asking each closing page first. */
  openSet(paths: readonly string[], active: string): void;
  requestClose(): void;
};

declare global {
  interface Window {
    __SP_SHELL__?: DesktopActions;
    __SP_DESKTOP__?: {
      version: string;
      /** The public version ("1.0.0"); version is the internal build number (C12). */
      productVersion?: string;
      windowId: string;
      platform: string;
      session?: boolean;
      /** saveAck: the client acknowledges each download request at once. */
      /** ack: the client acknowledges every request that carries req (lib/desktop-request). */
      /** pickImages: the client opens its own picture picker off its UI thread (aiPickImages). */
      capabilities?: { clipboardFiles?: boolean; saveAck?: boolean; ack?: boolean; pickImages?: boolean };
      /** Started with --debug-port: the shell exposes its actions as __SP_SHELL__ for the smoke test. */
      debug?: boolean;
      panel?: { id: string; name: string; url: string };
      /** The palette, backdrop, photos and AI answer style chosen last in any panel. */
      look?: { palette?: string; backdrop?: string; aiAnswer?: string; photo?: string; photoDark?: string };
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
/** The client picks pictures itself, without the browser's slow first file dialog. */
export function nativeImagePicker() {
  return isDesktop() && Boolean(window.__SP_DESKTOP__?.capabilities?.pickImages);
}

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

// Pages whose live interactive session would be dropped by replacing them:
// navigating away from a terminal or remote desktop opens a new tab instead.
// Browsing modules (files, ai, compose, services, etc.) reuse the current tab
// unless the user explicitly asks for a new tab (+ / Ctrl+T / middle-click).
const stickySections = new Set(["terminal", "desktop", "remote-desktop"]);

export function isStickyPath(path: string) {
  const clean = path.split("?", 1)[0].replace(/\/+$/, "");
  // Settings sections share these names (Settings → Terminal, → AI) but are forms, not live work.
  if (/\/settings(\/|$)/.test(clean)) return false;
  return stickySections.has(clean.slice(clean.lastIndexOf("/") + 1));
}

function hostIdOfPath(path: string) {
  const clean = path.split(/[?#]/, 1)[0];
  const match = clean.match(/\/hosts\/([^/]+)(?:\/|$)/);
  return match ? match[1] : "";
}

/**
 * Where a page opens in the title bar's tabs. An open page is switched to;
 * otherwise it takes over the current tab the way a browser link does, unless
 * a new tab was asked for or the current page holds live work. When leaving a
 * live session for another module on a host that already has a non-live tab
 * open, that host's tab is reused so one host does not fragment into many tabs.
 */
export function openDesktopTab(paths: readonly string[], active: string, next: string, newTab: boolean) {
  if (paths.includes(next)) return [...paths];
  const index = paths.indexOf(active);
  if (index >= 0 && !newTab && !isStickyPath(active)) {
    const replaced = [...paths];
    replaced[index] = next;
    return replaced;
  }
  if (!newTab && !isStickyPath(next)) {
    const nextHost = hostIdOfPath(next);
    if (nextHost) {
      const sameHostIdx = paths.findIndex((p) => p !== active && !isStickyPath(p) && hostIdOfPath(p) === nextHost);
      if (sameHostIdx >= 0) {
        const merged = [...paths];
        merged[sameHostIdx] = next;
        return merged;
      }
    }
  }
  const opened = [...paths];
  opened.splice(index >= 0 ? index + 1 : opened.length, 0, next);
  if (opened.length <= DESKTOP_TAB_LIMIT) return opened;
  const evict = opened.findIndex((path) => path !== next && path !== active && !isStickyPath(path));
  if (evict >= 0) opened.splice(evict, 1);
  else return [...paths];
  return opened;
}

/** Keep the window's role across password, QR and MFA sign-in. */
export function desktopLoginTarget(windowId = window.__SP_DESKTOP__?.windowId || "", search = window.location.search) {
  if (/^m[0-9]+$/.test(windowId)) return "/app/__mini";
  const next = new URLSearchParams(search).get("next") || "";
  return next.startsWith("/app/") && !/[\\\r\n]/.test(next) ? next : "/app/";
}

const TABS_PREFIX = "server-panel-desktop-tabs:";

function tabsKey() {
  return `${TABS_PREFIX}${window.__SP_DESKTOP__?.windowId || "main"}`;
}

/** A window that is gone for good does not need its tabs remembered. */
export function forgetDesktopTabs(windowId: string) {
  try {
    window.localStorage.removeItem(TABS_PREFIX + windowId);
  } catch {
    /* Nothing depends on this. */
  }
}

// Plain extra windows never come back, so what they saved is only left over.
function forgetPlainWindowTabs() {
  try {
    Object.keys(window.localStorage).filter((key) => key.startsWith(`${TABS_PREFIX}w`)).forEach((key) => window.localStorage.removeItem(key));
  } catch {
    /* Nothing depends on this. */
  }
}

/** A page moved out of the main window has a window of its own, without the navigation. */
export function isDetachedWindow() {
  return /^d[0-9a-z]+$/.test(window.__SP_DESKTOP__?.windowId || "");
}

/** The main window, moved-out pages and other panels' windows come back with the tabs they had. */
export function loadDesktopTabs(): { paths: string[]; active: string } | null {
  if (!isDesktop() || !/^(main|[dp][0-9a-z]+)$/.test(window.__SP_DESKTOP__?.windowId || "")) return null;
  if (window.__SP_DESKTOP__?.windowId === "main") forgetPlainWindowTabs();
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

/**
 * Seconds until the client asks again, when a local ability was refused
 * without asking because the user said No to it moments ago; 0 when the
 * refusal was the user's answer just now (or the answer was not a refusal).
 */
export function quietRefusalSeconds(response: Pick<Response, "status" | "headers">) {
  if (response.status !== 403 || response.headers.get("X-Gateway-Refusal") !== "recent") return 0;
  const seconds = Number(response.headers.get("Retry-After"));
  return Number.isFinite(seconds) && seconds > 0 ? Math.ceil(seconds) : 1;
}

/** The client's public version; the internal build number stays in About (C12). */
export function clientProductVersion() {
  const boot = typeof window === "undefined" ? undefined : window.__SP_DESKTOP__;
  return boot?.productVersion || boot?.version || "";
}

/** "1.0.0-rc.1 (2.1.408)": the product version with the client build the status bar shows. */
export function clientVersionLabel() {
  const boot = typeof window === "undefined" ? undefined : window.__SP_DESKTOP__;
  const product = clientProductVersion();
  return boot?.version && product && product !== boot.version ? `${product} (${boot.version})` : product;
}
