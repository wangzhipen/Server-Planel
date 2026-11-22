// The assistant's preferences and small hooks.
import { useEffect, useState } from "react";
import { v8Api } from "@/api/v8";
import type { ReasoningEffort } from "@/components/reasoning-effort-picker";
import type { ChatMode } from "@/lib/ai-chat";

/* ---------- preferences ---------- */

interface Prefs {
  providerId?: string;
  model?: string;
  mode?: ChatMode;
  reasoningEfforts?: Record<string, ReasoningEffort | "">;
  memory?: boolean;
  sidebar?: boolean;
  autonomy?: "confirm" | "auto";
  /** The permission mode (DA6): default, acceptEdits, plan or auto. */
  permissionMode?: "default" | "acceptEdits" | "plan" | "auto";
  /** Review mode (DA7): file edits wait for the person to accept them. */
  reviewEdits?: boolean;
  /** Context size in tokens; 0 is automatic, unset is the default. */
  contextWindow?: number;
}

export const PREFS_KEY = "server-panel-ai-prefs-v1";
const prefsKey = PREFS_KEY;

export function readPrefs(): Prefs {
  try {
    return JSON.parse(window.localStorage.getItem(prefsKey) || "{}") as Prefs;
  } catch {
    return {};
  }
}

export function writePrefs(patch: Prefs) {
  try {
    window.localStorage.setItem(prefsKey, JSON.stringify({ ...readPrefs(), ...patch }));
  } catch {
    /* preferences only */
  }
}

/** The element's current size (0 until measured). */
export function useElementSize(ref: React.RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ width: 0, height: 0 });
  useEffect(() => {
    const node = ref.current;
    if (!node || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(([entry]) => setSize({ width: Math.round(entry.contentRect.width), height: Math.round(entry.contentRect.height) }));
    observer.observe(node);
    return () => observer.disconnect();
  }, [ref]);
  return size;
}

/** Re-renders every `interval` ms while active (for live timers). */
export function useNow(active: boolean, interval = 100) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!active) return;
    setNow(Date.now());
    const timer = window.setInterval(() => setNow(Date.now()), interval);
    return () => window.clearInterval(timer);
  }, [active, interval]);
  return now;
}

/** The list and its search are on this side, so they need every conversation.
 * A row that moves between two pages comes twice; one row per conversation. */
export async function loadAllConversations(signal?: AbortSignal) {
  const page = (offset: number) => v8Api.call<{ conversations?: Array<Record<string, unknown>>; total?: number }>("GET", "/api/v8/ai/conversations", undefined, { signal, query: { limit: 50, offset } });
  const first = await page(0);
  const rows = new Map((first.conversations || []).map((row) => [String(row.id), row]));
  for (let offset = rows.size; offset < Number(first.total || 0); offset += 50) {
    const next = await page(offset);
    if (!next.conversations?.length) break;
    for (const row of next.conversations) rows.set(String(row.id), row);
  }
  return { ...first, conversations: [...rows.values()] };
}

/** Tells every assistant instance (page and floating window) that the model
 * settings changed. */
export const configEvent = "server-panel:ai-config-changed";
