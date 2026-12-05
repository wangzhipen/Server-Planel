import { useV8Query } from "@/hooks/use-v8-query";

/** One release in the panel's built-in changelog; area is panel, agent or client. */
export type ChangelogEntry = { release: number; date: string; items: Array<{ area: string; zh: string; en: string; path?: string }> };

/** The release number in a version: 325 in "v1.1.0-16fd5c87-r325" or "2.0.325". */
export function releaseOf(version?: string) {
  const text = String(version || "");
  const match = /-r(\d+)/.exec(text) || /^\d+\.\d+\.(\d+)$/.exec(text);
  return match ? Number(match[1]) : 0;
}

/** Releases after from up to to (0: no limit) with the given area's items only, newest first. */
export function notesBetween(entries: ChangelogEntry[], from: number, to: number, area: string) {
  return entries
    .filter((entry) => entry.release > from && (!to || entry.release <= to))
    .map((entry) => ({ ...entry, items: entry.items.filter((item) => item.area === area) }))
    .filter((entry) => entry.items.length > 0);
}

export function useChangelog(enabled = true) {
  return useV8Query((signal) => fetch("/desktop/changelog.json", { signal, credentials: "same-origin" }).then((response) => (response.ok ? response.json() : [])).then((value) => (Array.isArray(value) ? (value as ChangelogEntry[]) : [])), [enabled], { enabled, passSignal: true, dedupKey: "changelog" });
}
