import { DESKTOP_TAB_LIMIT } from "@/lib/desktop";

/* Workspaces: named sets of tabs, saved on this computer for each panel, so
   a set of pages used together (a host's terminal, its logs and monitoring)
   comes back in one step. */

export type WorkspaceTab = { path: string; title: string };
export type Workspace = { id: string; name: string; tabs: WorkspaceTab[]; active: string; savedAt: number };

export const WORKSPACE_LIMIT = 20;
const NAME_LIMIT = 40;
const PREFIX = "server-panel-desktop-workspaces:";

function storageKey(panelId = window.__SP_DESKTOP__?.panel?.id || "default") {
  return PREFIX + panelId;
}

function cleanPath(value: unknown) {
  return typeof value === "string" && value.startsWith("/") && !value.startsWith("//") && !/[\\\r\n]/.test(value) && value.length <= 600;
}

/** Workspaces from stored JSON, dropping anything that is not one. */
export function parseWorkspaces(text: string | null): Workspace[] {
  let data: unknown;
  try { data = JSON.parse(text || "[]"); } catch { return []; }
  if (!Array.isArray(data)) return [];
  const seen = new Set<string>();
  return data.flatMap((raw): Workspace[] => {
    const item = raw as Record<string, unknown>;
    const id = typeof item?.id === "string" ? item.id : "";
    const name = typeof item?.name === "string" ? item.name.trim().slice(0, NAME_LIMIT) : "";
    if (!/^[a-z0-9-]{1,40}$/.test(id) || !name || seen.has(id) || !Array.isArray(item.tabs)) return [];
    const paths = new Set<string>();
    const tabs = (item.tabs as unknown[]).flatMap((tab): WorkspaceTab[] => {
      const entry = tab as Record<string, unknown>;
      if (!cleanPath(entry?.path) || paths.has(entry.path as string)) return [];
      paths.add(entry.path as string);
      return [{ path: entry.path as string, title: typeof entry.title === "string" ? entry.title.slice(0, 80) : "" }];
    }).slice(0, DESKTOP_TAB_LIMIT);
    if (!tabs.length) return [];
    seen.add(id);
    const active = typeof item.active === "string" && tabs.some((tab) => tab.path === item.active) ? item.active : tabs[0].path;
    return [{ id, name, tabs, active, savedAt: typeof item.savedAt === "number" ? item.savedAt : 0 }];
  }).slice(0, WORKSPACE_LIMIT);
}

export function loadWorkspaces(panelId?: string): Workspace[] {
  try { return parseWorkspaces(window.localStorage.getItem(storageKey(panelId))); } catch { return []; }
}

export function storeWorkspaces(list: Workspace[], panelId?: string) {
  try {
    window.localStorage.setItem(storageKey(panelId), JSON.stringify(list.slice(0, WORKSPACE_LIMIT)));
    window.dispatchEvent(new Event("server-panel:workspaces"));
    return true;
  } catch {
    return false;
  }
}

/**
 * The list with a workspace saved from the given tabs: a workspace of the
 * same name is replaced in place, a new one goes first. Null when the list
 * is full or there is nothing to save.
 */
export function saveWorkspace(list: Workspace[], name: string, tabs: WorkspaceTab[], active: string, now = Date.now()): Workspace[] | null {
  const clean = name.trim().slice(0, NAME_LIMIT);
  const kept = tabs.filter((tab) => cleanPath(tab.path)).slice(0, DESKTOP_TAB_LIMIT).map((tab) => ({ path: tab.path, title: tab.title.slice(0, 80) }));
  if (!clean || !kept.length) return null;
  const existing = list.find((item) => item.name.toLowerCase() === clean.toLowerCase());
  const workspace: Workspace = { id: existing?.id || `w${now.toString(36)}${Math.random().toString(36).slice(2, 6)}`, name: clean, tabs: kept, active: kept.some((tab) => tab.path === active) ? active : kept[0].path, savedAt: now };
  if (existing) return list.map((item) => item.id === existing.id ? workspace : item);
  if (list.length >= WORKSPACE_LIMIT) return null;
  return [workspace, ...list];
}

export function renameWorkspace(list: Workspace[], id: string, name: string): Workspace[] | null {
  const clean = name.trim().slice(0, NAME_LIMIT);
  if (!clean || list.some((item) => item.id !== id && item.name.toLowerCase() === clean.toLowerCase())) return null;
  return list.map((item) => item.id === id ? { ...item, name: clean } : item);
}

/** Moves a workspace one place up or down. */
export function moveWorkspace(list: Workspace[], id: string, step: -1 | 1): Workspace[] {
  const index = list.findIndex((item) => item.id === id);
  const target = index + step;
  if (index < 0 || target < 0 || target >= list.length) return list;
  const next = [...list];
  [next[index], next[target]] = [next[target], next[index]];
  return next;
}
