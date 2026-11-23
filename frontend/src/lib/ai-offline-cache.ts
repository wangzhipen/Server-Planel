// A small copy of the Agent's recent conversations and runs on this computer
// (plan CA8), so the Agent panel is not blank while the panel server cannot be
// reached. It is read-only, bounded, kept per user, and lives in this panel's
// own storage: each panel the client connects to has its own origin, so one
// panel's conversations never show in another's (plan CA9). Signing out
// clears it.

export const OFFLINE_KEY = "server-panel:agent-offline";
export const OFFLINE_CONVERSATIONS = 8;
export const OFFLINE_MESSAGES = 60;
export const OFFLINE_TEXT = 4000;
export const OFFLINE_BYTES = 400_000;

export type OfflineMessage = { role: "user" | "assistant" | "tool" | "note"; text: string };
export type OfflineConversation = { id: string; title: string; at: number; messages: OfflineMessage[] };
export type OfflineRun = { id: string; title: string; status: string; at: string; conversationId?: string };
export type OfflineCache = { user: string; conversations: OfflineConversation[]; runs: OfflineRun[] };

type Item = { role: string; content: string; pending?: boolean; failed?: boolean; silent?: boolean; tool?: { toolName: string; status: string; resolution?: string; result?: unknown } };

function storage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function readOffline(user: string): OfflineCache {
  const empty: OfflineCache = { user, conversations: [], runs: [] };
  try {
    const parsed = JSON.parse(storage()?.getItem(OFFLINE_KEY) || "null") as OfflineCache | null;
    // Another user's copy is not shown.
    if (!parsed || parsed.user !== user || !Array.isArray(parsed.conversations) || !Array.isArray(parsed.runs)) return empty;
    return parsed;
  } catch {
    return empty;
  }
}

function write(cache: OfflineCache) {
  const store = storage();
  if (!store) return;
  const next = { ...cache, conversations: [...cache.conversations] };
  let raw = JSON.stringify(next);
  // Oldest conversations go first until it fits.
  while (raw.length > OFFLINE_BYTES && next.conversations.length > 1) {
    next.conversations.pop();
    raw = JSON.stringify(next);
  }
  try {
    store.setItem(OFFLINE_KEY, raw);
  } catch {
    /* Full or refused: the panel works the same without it. */
  }
}

/** The messages kept of one conversation: finished ones, the text only, a tool as its name and outcome. */
export function offlineMessages(items: readonly Item[]): OfflineMessage[] {
  const kept: OfflineMessage[] = [];
  for (const item of items) {
    if (item.pending || item.failed || item.silent) continue;
    if (item.role === "tool" && item.tool) {
      const data = item.tool.result && typeof item.tool.result === "object" ? item.tool.result as Record<string, unknown> : {};
      const summary = typeof data.summary === "string" ? data.summary.split("\n", 1)[0] : "";
      kept.push({ role: "tool", text: [item.tool.toolName, item.tool.resolution || item.tool.status, summary].filter(Boolean).join(" · ").slice(0, 300) });
      continue;
    }
    if ((item.role === "user" || item.role === "assistant" || item.role === "note") && item.content.trim()) kept.push({ role: item.role, text: item.content.slice(0, OFFLINE_TEXT) });
  }
  return kept.slice(-OFFLINE_MESSAGES);
}

export function rememberConversation(user: string, id: string, title: string, items: readonly Item[], now = Date.now()) {
  if (!user || !id) return;
  const messages = offlineMessages(items);
  if (!messages.length) return;
  const cache = readOffline(user);
  const others = cache.conversations.filter((item) => item.id !== id);
  write({ ...cache, conversations: [{ id, title: title.slice(0, 120), at: now, messages }, ...others].slice(0, OFFLINE_CONVERSATIONS) });
}

export function rememberRuns(user: string, runs: readonly OfflineRun[]) {
  if (!user) return;
  const cache = readOffline(user);
  write({ ...cache, runs: runs.slice(0, 20).map((run) => ({ id: run.id, title: run.title.slice(0, 120), status: run.status, at: run.at, ...(run.conversationId ? { conversationId: run.conversationId } : {}) })) });
}

export function forgetOffline() {
  try {
    storage()?.removeItem(OFFLINE_KEY);
  } catch {
    /* nothing kept */
  }
}

function stored(): OfflineCache | null {
  try {
    const parsed = JSON.parse(storage()?.getItem(OFFLINE_KEY) || "null") as OfflineCache | null;
    return parsed && Array.isArray(parsed.conversations) && Array.isArray(parsed.runs) ? parsed : null;
  } catch {
    return null;
  }
}

/** A deleted conversation leaves the offline copy too, with its runs. */
export function forgetConversation(id: string) {
  const cache = stored();
  if (!cache || !id) return;
  write({ ...cache, conversations: cache.conversations.filter((item) => item.id !== id), runs: cache.runs.filter((run) => run.conversationId !== id) });
}

/** A renamed conversation keeps its new title offline. */
export function renameOfflineConversation(id: string, title: string) {
  const cache = stored();
  if (!cache || !id || !cache.conversations.some((item) => item.id === id)) return;
  write({ ...cache, conversations: cache.conversations.map((item) => (item.id === id ? { ...item, title: title.slice(0, 120) } : item)) });
}
