// Settings sync for the desktop client (plan C9): workspaces, shortcuts,
// snippets and appearance kept with the panel account (sealed by the panel),
// so signing in on another computer brings them back. Opt-in per computer.

/** Stored on this computer: whether sync is on and which copy it last matched. */
export type SyncState = { enabled: boolean; version: number; hash: string; at: number };
export type SyncSnapshot = { storage: Record<string, string>; shortcuts: Record<string, string> };

const STATE_KEY = "server-panel-client-sync";
const WORKSPACE_PREFIX = "server-panel-desktop-workspaces:";
/** Plain keys synced as they are. */
const PLAIN_KEYS = ["server-panel-terminal-snippets-v1", "server-panel-terminal-prefs-v1", "server-panel-theme", "server-panel-panel-palette", "server-panel-language"];
/** Appearance preferences synced; photos stay on each computer (large, and personal). */
const PREFERENCE_KEY = "server-panel-preferences";
const PREFERENCE_FIELDS = ["palette", "accent", "aiAnswer", "fontScale", "density", "reduceMotion", "landing", "hour12", "showSeconds"];
export const SHORTCUT_FIELDS = ["hotkeyShow", "hotkeyPalette", "hotkeyDrop", "hotkeyAI"] as const;
export type ShortcutField = (typeof SHORTCUT_FIELDS)[number];
const VALUE_LIMIT = 64 * 1024;

type Storage = Pick<globalThis.Storage, "getItem" | "setItem" | "length" | "key">;

export function loadSyncState(storage: Storage): SyncState {
  try {
    const value = JSON.parse(storage.getItem(STATE_KEY) || "{}") as Partial<SyncState>;
    return { enabled: value.enabled === true, version: Number(value.version) || 0, hash: String(value.hash || ""), at: Number(value.at) || 0 };
  } catch {
    return { enabled: false, version: 0, hash: "", at: 0 };
  }
}

export function saveSyncState(storage: Storage, state: SyncState) {
  try {
    storage.setItem(STATE_KEY, JSON.stringify(state));
  } catch {
    /* Storage refused: sync starts over next time. */
  }
}

/** What this computer would sync now. */
export function collectSnapshot(storage: Storage, shortcuts: Partial<Record<ShortcutField, string>>): SyncSnapshot {
  const out: Record<string, string> = {};
  const keep = (key: string) => {
    const value = storage.getItem(key);
    if (value !== null && value.length <= VALUE_LIMIT) out[key] = value;
  };
  PLAIN_KEYS.forEach(keep);
  for (let index = 0; index < storage.length; index++) {
    const key = storage.key(index);
    if (key?.startsWith(WORKSPACE_PREFIX)) keep(key);
  }
  try {
    const preferences = JSON.parse(storage.getItem(PREFERENCE_KEY) || "null") as Record<string, unknown> | null;
    if (preferences) out[PREFERENCE_KEY] = JSON.stringify(Object.fromEntries(PREFERENCE_FIELDS.filter((field) => field in preferences).map((field) => [field, preferences[field]])));
  } catch {
    /* Unreadable preferences are not synced. */
  }
  const keys: Record<string, string> = {};
  for (const field of SHORTCUT_FIELDS) if (shortcuts[field]) keys[field] = String(shortcuts[field]);
  return { storage: out, shortcuts: keys };
}

/** A stable fingerprint of a snapshot, to tell whether anything changed. */
export function snapshotHash(snapshot: SyncSnapshot) {
  const text = JSON.stringify([Object.entries(snapshot.storage).sort(), Object.entries(snapshot.shortcuts).sort()]);
  let hash = 2166136261;
  for (let index = 0; index < text.length; index++) hash = Math.imul(hash ^ text.charCodeAt(index), 16777619);
  return (hash >>> 0).toString(16) + ":" + text.length;
}

/** Reads a copy the panel sent back, dropping anything that is not ours. */
export function parseSnapshot(data: unknown): SyncSnapshot | null {
  const value = data as { storage?: unknown; shortcuts?: unknown } | null;
  if (!value || typeof value.storage !== "object" || value.storage === null) return null;
  const storage: Record<string, string> = {};
  for (const [key, item] of Object.entries(value.storage as Record<string, unknown>)) {
    const allowed = PLAIN_KEYS.includes(key) || key === PREFERENCE_KEY || (key.startsWith(WORKSPACE_PREFIX) && key.length < 200);
    if (allowed && typeof item === "string" && item.length <= VALUE_LIMIT) storage[key] = item;
  }
  const shortcuts: Record<string, string> = {};
  const rawShortcuts = (value.shortcuts || {}) as Record<string, unknown>;
  for (const field of SHORTCUT_FIELDS) {
    const item = rawShortcuts[field];
    if (typeof item === "string" && /^[A-Za-z0-9+]{1,40}$/.test(item)) shortcuts[field] = item;
  }
  return { storage, shortcuts };
}

/** Writes a copy onto this computer; appearance merges into the local preferences. */
export function applySnapshot(storage: Storage, snapshot: SyncSnapshot) {
  for (const [key, value] of Object.entries(snapshot.storage)) {
    if (key === PREFERENCE_KEY) {
      try {
        const local = JSON.parse(storage.getItem(PREFERENCE_KEY) || "{}") as Record<string, unknown>;
        const remote = JSON.parse(value) as Record<string, unknown>;
        storage.setItem(PREFERENCE_KEY, JSON.stringify({ ...local, ...Object.fromEntries(PREFERENCE_FIELDS.filter((field) => field in remote).map((field) => [field, remote[field]])) }));
      } catch {
        /* A broken copy leaves the local preferences alone. */
      }
      continue;
    }
    storage.setItem(key, value);
  }
}
