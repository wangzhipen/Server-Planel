// What's new after an upgrade (the "本次更新" dialog): which panel items of the
// built-in changelog to show, and the last release this browser has seen.
import { notesBetween, type ChangelogEntry } from "@/lib/changelog";

export const WHATS_NEW_KEY = "sp.whatsNew.seen";
export const WHATS_NEW_OPEN_EVENT = "sp:whats-new";
const FIRST_VISIT_DAYS = 7;

export type WhatsNewItem = { release: number; zh: string; en: string; path?: string };

/** An in-panel address from the changelog, or "" for anything else. */
export function safeChangelogPath(path?: string) {
  const value = String(path || "");
  return /^\/[a-z0-9/_-]*$/i.test(value) && !value.startsWith("//") ? value : "";
}

/** Panel items after seen up to current, newest first. A browser that has seen
 * none gets the releases of the last week before current. */
export function whatsNewItems(entries: ChangelogEntry[], current: number, seen: number) {
  if (!current || seen >= current) return [];
  let from = seen;
  if (!from) {
    const latest = entries.find((entry) => entry.release <= current);
    if (!latest) return [];
    const cutoff = Date.parse(latest.date) - (FIRST_VISIT_DAYS - 1) * 86_400_000;
    const recent = entries.filter((entry) => entry.release <= current && Date.parse(entry.date) >= cutoff);
    from = Math.min(...recent.map((entry) => entry.release)) - 1;
  }
  return notesBetween(entries, from, current, "panel").flatMap((entry) =>
    entry.items.map((item) => ({ release: entry.release, zh: item.zh, en: item.en, path: safeChangelogPath(item.path) || undefined })),
  );
}

export function readSeenRelease() {
  try {
    return Number(window.localStorage.getItem(WHATS_NEW_KEY)) || 0;
  } catch {
    return 0;
  }
}

export function writeSeenRelease(release: number) {
  try {
    window.localStorage.setItem(WHATS_NEW_KEY, String(release));
  } catch {
    /* private window: the dialog shows again next time, nothing else breaks */
  }
}

/** Opens the dialog with the last week's changes (Settings → About). */
export function openWhatsNew() {
  window.dispatchEvent(new Event(WHATS_NEW_OPEN_EVENT));
}
