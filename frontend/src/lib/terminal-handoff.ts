// A terminal keeps running in the client's gateway while its page moves to another
// window. The page leaving writes down which shells it had and which window should
// pick them up; the other window's terminal page reads that back.

export type HandoffSession = { relay: string; title: string };
type Stored = { at: number; target: string; sessions: HandoffSession[] };

export const TERMINAL_HANDOFF_EVENT = "server-panel:terminal-handoff";
export const TERMINAL_HANDOFF_CANCEL_EVENT = "server-panel:terminal-handoff-cancel";
export type HandoffRequest = { path: string; target: string; moved?: string };

// The gateway ends a shell nobody has claimed after 60 seconds.
const HANDOFF_LIFETIME_MS = 55_000;
const handoffPrefix = "server-panel-terminal-handoff:";
const livePrefix = "server-panel-terminal-live:";

export function newRelayId() {
  return crypto.randomUUID();
}

export function handoffKey(hostId: string) {
  return handoffPrefix + hostId;
}

/**
 * Asks the terminal page on this tab, if there is one, to hand its shells to a
 * window. Returns the path that window should open.
 */
export function announceHandoff(path: string, target: string) {
  const request: HandoffRequest = { path, target };
  window.dispatchEvent(new CustomEvent(TERMINAL_HANDOFF_EVENT, { detail: request }));
  return request.moved || path;
}

export function cancelHandoff(path: string, target: string) {
  window.dispatchEvent(new CustomEvent(TERMINAL_HANDOFF_CANCEL_EVENT, { detail: { path, target } }));
}

export function storeHandoff(hostId: string, target: string, sessions: HandoffSession[]) {
  try {
    window.localStorage.setItem(handoffKey(hostId), JSON.stringify({ at: Date.now(), target, sessions } satisfies Stored));
  } catch {
    /* The shells then end as if their window had closed. */
  }
}

/** The shells waiting for this window, once. */
export function takeHandoff(hostId: string, windowId: string, now = Date.now()): HandoffSession[] {
  try {
    const raw = window.localStorage.getItem(handoffKey(hostId));
    if (!raw) return [];
    const stored = JSON.parse(raw) as Partial<Stored>;
    if (stored.target !== windowId) return typeof stored.at === "number" && now - stored.at < HANDOFF_LIFETIME_MS ? [] : forget(hostId);
    window.localStorage.removeItem(handoffKey(hostId));
    if (typeof stored.at !== "number" || now - stored.at >= HANDOFF_LIFETIME_MS || !Array.isArray(stored.sessions)) return [];
    return stored.sessions.filter((item) => typeof item?.relay === "string" && typeof item?.title === "string");
  } catch {
    return [];
  }
}

function forget(hostId: string): HandoffSession[] {
  window.localStorage.removeItem(handoffKey(hostId));
  return [];
}

function liveKey(page: string, hostId: string) {
  return `${livePrefix}${page}:${hostId}`;
}

/**
 * What a page had open, so reloading it comes back to the same shells. Kept per
 * page: two terminal tabs on one host must never end up sharing a shell.
 */
export function saveLiveSessions(page: string, hostId: string, sessions: HandoffSession[]) {
  try {
    if (sessions.length) window.sessionStorage.setItem(liveKey(page, hostId), JSON.stringify(sessions));
    else window.sessionStorage.removeItem(liveKey(page, hostId));
  } catch {
    /* A reload then starts new shells. */
  }
}

export function takeLiveSessions(page: string, hostId: string): HandoffSession[] {
  try {
    const raw = window.sessionStorage.getItem(liveKey(page, hostId));
    window.sessionStorage.removeItem(liveKey(page, hostId));
    const stored = raw ? JSON.parse(raw) as HandoffSession[] : [];
    return Array.isArray(stored) ? stored.filter((item) => typeof item?.relay === "string" && typeof item?.title === "string") : [];
  } catch {
    return [];
  }
}
