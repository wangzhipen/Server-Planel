// Several conversations at once (DA5): what each conversation's latest run is
// doing, for the chat list and the client's conversation tabs, and which
// tabs are open. Runs go on on the panel whichever conversation is shown;
// a finished one stays marked until the person opens it. Kept free of React
// for testing.
import { runState, type AIRun } from "@/lib/ai-runs";

export type SessionState = "running" | "waiting" | "done" | "failed";

/** How long a finished run that nobody opened stays marked. */
const UNSEEN_FOR_MS = 24 * 60 * 60 * 1000;
export const MAX_TABS = 8;

const SEEN_KEY = "server-panel:ai-seen";
const TABS_KEY = "server-panel:ai-tabs";

/** Each conversation's state from the run history (newest run first). A
 * finished run counts only when it ended after the person last looked. */
export function sessionStates(runs: readonly AIRun[], seen: Readonly<Record<string, string>>, now: number): Map<string, SessionState> {
  const out = new Map<string, SessionState>();
  // Only a conversation's newest run counts.
  const decided = new Set<string>();
  for (const run of runs) {
    const id = run.conversationId || "";
    if (!id || decided.has(id)) continue;
    decided.add(id);
    const state = runState(run, now);
    if (state === "running" || state === "paused") {
      out.set(id, "running");
      continue;
    }
    if (state === "waiting") {
      out.set(id, "waiting");
      continue;
    }
    const ended = Date.parse(run.finishedAt || run.updatedAt || "") || 0;
    const looked = Date.parse(seen[id] || "") || 0;
    if (!ended || now - ended > UNSEEN_FOR_MS || looked >= ended) continue;
    // A run the person cancelled is no news.
    if (state === "completed") out.set(id, "done");
    else if (state === "failed") out.set(id, "failed");
  }
  return out;
}

/** Newly running conversations that now wait for the person, and those
 * that finished, since the previous look. */
export function sessionChanges(before: ReadonlyMap<string, SessionState>, after: ReadonlyMap<string, SessionState>) {
  const waiting: string[] = [];
  const finished: string[] = [];
  for (const [id, state] of after) {
    const previous = before.get(id);
    if (state === "waiting" && previous === "running") waiting.push(id);
    if ((state === "done" || state === "failed") && (previous === "running" || previous === "waiting")) finished.push(id);
  }
  return { waiting, finished };
}

function readJSON<T>(key: string, fallback: T): T {
  try {
    const raw = window.localStorage.getItem(key);
    return raw ? (JSON.parse(raw) as T) : fallback;
  } catch {
    return fallback;
  }
}

function writeJSON(key: string, value: unknown) {
  try {
    window.localStorage.setItem(key, JSON.stringify(value));
  } catch {
    // A convenience; the page works without it.
  }
}

export function readSeen(): Record<string, string> {
  const value = readJSON<Record<string, string>>(SEEN_KEY, {});
  return value && typeof value === "object" ? value : {};
}

/** The person looked at the conversation now. */
export function markSeen(conversationId: string, at = new Date().toISOString()) {
  if (!conversationId) return;
  const seen = readSeen();
  seen[conversationId] = at;
  // Only the most recent few hundred are kept.
  const entries = Object.entries(seen).sort((a, b) => b[1].localeCompare(a[1])).slice(0, 300);
  writeJSON(SEEN_KEY, Object.fromEntries(entries));
}

export function readTabs(): string[] {
  const value = readJSON<unknown>(TABS_KEY, []);
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string" && item.length > 0).slice(0, MAX_TABS) : [];
}

export function writeTabs(tabs: readonly string[]) {
  writeJSON(TABS_KEY, tabs.slice(0, MAX_TABS));
}

/** Adds a conversation as a tab; past the limit the oldest tab that is not
 * busy (by the states given) makes room. */
export function addTab(tabs: readonly string[], id: string, states: ReadonlyMap<string, SessionState> = new Map()): string[] {
  if (!id || tabs.includes(id)) return [...tabs];
  const next = [...tabs, id];
  while (next.length > MAX_TABS) {
    const index = next.findIndex((tab) => tab !== id && states.get(tab) !== "running" && states.get(tab) !== "waiting");
    next.splice(index >= 0 ? index : 0, 1);
  }
  return next;
}

/** Closes a tab; when it was the one shown, says which to show instead
 * (the neighbour on the right, else the left; "" for a new chat). */
export function closeTab(tabs: readonly string[], id: string, shown: string): { tabs: string[]; show?: string } {
  const index = tabs.indexOf(id);
  if (index < 0) return { tabs: [...tabs] };
  const next = tabs.filter((tab) => tab !== id);
  if (id !== shown) return { tabs: next };
  return { tabs: next, show: next[index] || next[index - 1] || "" };
}

let viewing = "";

/** The AI page says which conversation it shows ("" when none or gone). */
export function setViewingConversation(conversationId: string) {
  viewing = conversationId;
}

/** Whether the person is looking at this conversation right now. */
export function watchingConversation(conversationId: string | undefined): boolean {
  if (!conversationId || viewing !== conversationId) return false;
  return typeof document === "undefined" || (!document.hidden && document.hasFocus());
}
