// Optional modules: Kubernetes, the VM lab, MCP (AI & extensions) and plugins.
// A panel run by one person rarely needs them, so each stays out of the
// interface until an administrator turns it on (Settings → Advanced). The
// switch is panel-wide and kept on the server (GET/PUT /api/v8/settings/modules),
// so every device and the Windows client agree.
//
// Hiding is an interface matter: a module that is off keeps its routes and
// APIs. Its navigation, search, launcher and quick-action entries and its
// links are left out, and its address shows a notice (ModuleGate) instead of
// the page.
import { useEffect, useSyncExternalStore } from "react";
import { v8Api } from "@/api/v8";
import type { V8PanelModules, V8PanelModulesResult } from "@/api/generated/v8";
import { appRelativePath, routeFromPath, type RouteKey } from "@/app/routes";
import { isDesktop } from "@/lib/desktop";

export const OPTIONAL_MODULES = ["k8s", "vmlab", "mcp", "plugins"] as const satisfies readonly RouteKey[];
export type OptionalModule = (typeof OPTIONAL_MODULES)[number];
/** Advanced features that are sections of a page rather than pages: single
 * sign-on (Settings → Security) and audit keeping (the audit page's archive
 * and seals view). Off, their screens are left out; audit records and seals
 * are still made. */
export const ADVANCED_FEATURES = ["sso", "auditKeep"] as const;
export type AdvancedFeature = (typeof ADVANCED_FEATURES)[number];
export type ModuleSwitches = Record<OptionalModule | AdvancedFeature, boolean>;

/** A fresh panel shows none of them. */
export const DEFAULT_MODULES: ModuleSwitches = Object.freeze({ k8s: false, vmlab: false, mcp: false, plugins: false, sso: false, auditKeep: false });
/** A panel that predates the switch shows everything, as it always did. */
export const ALL_MODULES: ModuleSwitches = Object.freeze({ k8s: true, vmlab: true, mcp: true, plugins: true, sso: true, auditKeep: true });

// Names and copy: i18n/pages/panel-modules.ts (panelModules.name.<module>).
export const MODULE_SETTINGS_PATH = "/settings/advanced";

export function isOptionalModule(route: string): route is OptionalModule {
  return (OPTIONAL_MODULES as readonly string[]).includes(route);
}

/** Pages only the Windows client shows: the code editor is built for the
 * desktop (this computer's folders, its debuggers and language servers).
 * In a browser or on a phone it is left out of the navigation, search,
 * links and what's new, and its address says where to find it. */
export const DESKTOP_ONLY_ROUTES = ["ide"] as const satisfies readonly RouteKey[];

export function isDesktopOnly(route: RouteKey | string): boolean {
  return (DESKTOP_ONLY_ROUTES as readonly string[]).includes(route);
}

/** Whether a route's page is shown with these switches (and, for the
 * client's own pages, only inside the client). */
export function routeShown(route: RouteKey | string, modules: ModuleSwitches, desktop = isDesktop()): boolean {
  if (!desktop && isDesktopOnly(route)) return false;
  return !isOptionalModule(route) || modules[route];
}

/** Whether an address (app-relative or with the /app prefix) leads to a shown page. */
export function pathShown(path: string, modules: ModuleSwitches, desktop = isDesktop()): boolean {
  const relative = appRelativePath((path || "/").split(/[?#]/, 1)[0]);
  // routeFromPath sends every unknown address to the overview; only the
  // optional modules' and the client's own prefixes are of interest here.
  return routeShown(routeFromPath(relative), modules, desktop);
}

/** Navigation groups without the entries of modules that are off. */
export function filterNavGroups<T extends { keys: readonly RouteKey[] }>(groups: readonly T[], modules: ModuleSwitches, desktop = isDesktop()): T[] {
  return groups.map((group) => ({ ...group, keys: group.keys.filter((key) => routeShown(key, modules, desktop)) }));
}

/** The switches as the server sent them; anything missing is off. */
export function normalizeModules(value: Partial<V8PanelModules> | undefined | null): ModuleSwitches {
  return { k8s: value?.k8s === true, vmlab: value?.vmlab === true, mcp: value?.mcp === true, plugins: value?.plugins === true, sso: value?.sso === true, auditKeep: value?.auditKeep === true };
}

// One copy for the whole app, kept in sync by subscription.
const cacheKey = "server-panel-modules";
type Snapshot = { modules: ModuleSwitches; ready: boolean };

function cached(): ModuleSwitches | undefined {
  try {
    const raw = window.localStorage.getItem(cacheKey);
    return raw ? normalizeModules(JSON.parse(raw) as Partial<V8PanelModules>) : undefined;
  } catch {
    return undefined;
  }
}

function remember(modules: ModuleSwitches) {
  try { window.localStorage.setItem(cacheKey, JSON.stringify(modules)); } catch { /* a cache only */ }
}

// The last value this browser saw draws the navigation at once; the
// server's answer settles it. Until that answer, a module's address waits
// rather than showing "turned off" for a moment.
let snapshot: Snapshot = { modules: (typeof window !== "undefined" && cached()) || DEFAULT_MODULES, ready: false };
const listeners = new Set<() => void>();
let loading: Promise<void> | null = null;
let loadedAt = 0;

function publish(next: Snapshot) {
  snapshot = next;
  listeners.forEach((listener) => listener());
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

/** Reads the switches from the server (again once a minute at most, unless forced). */
export function loadPanelModules(force = false): Promise<void> {
  if (loading) return loading;
  if (!force && snapshot.ready && Date.now() - loadedAt < 60_000) return Promise.resolve();
  loading = v8Api.call<V8PanelModulesResult>("GET", "/api/v8/settings/modules")
    .then((response) => {
      const modules = normalizeModules(response?.modules);
      remember(modules);
      publish({ modules, ready: true });
    })
    .catch((error: { status?: number }) => {
      // A panel without the switch (an older server the client connects to)
      // shows every module, as before. Any other failure keeps what is known.
      publish({ modules: error?.status === 404 ? ALL_MODULES : snapshot.modules, ready: true });
    })
    .finally(() => {
      loadedAt = Date.now();
      loading = null;
    });
  return loading;
}

/** Saves the switches (administrators only; the server refuses anyone else). */
export async function savePanelModules(modules: ModuleSwitches): Promise<ModuleSwitches> {
  const response = await v8Api.call<V8PanelModulesResult>("PUT", "/api/v8/settings/modules", { modules });
  const saved = normalizeModules(response?.modules);
  remember(saved);
  loadedAt = Date.now();
  publish({ modules: saved, ready: true });
  return saved;
}

/** The switches for rendering; the first user starts the read. */
export function usePanelModules(): Snapshot {
  const value = useSyncExternalStore(subscribe, () => snapshot, () => snapshot);
  useEffect(() => {
    void loadPanelModules();
    // Another device may have changed them: read again when the window
    // comes back (at most once a minute).
    const again = () => { if (document.visibilityState === "visible") void loadPanelModules(); };
    document.addEventListener("visibilitychange", again);
    return () => document.removeEventListener("visibilitychange", again);
  }, []);
  return value;
}

/** The current switches outside React. */
export function peekPanelModules(): Snapshot {
  return snapshot;
}

/** For tests: forget what was loaded. */
export function resetPanelModulesForTests(next: Snapshot = { modules: DEFAULT_MODULES, ready: false }) {
  loading = null;
  loadedAt = 0;
  publish(next);
}
