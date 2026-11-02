// The search's short memory of what was opened, so the next jump is one key away.
const KEY = "server-panel-palette-recent";
const LIMIT = 5;

export function readRecentChoices(): string[] {
  try {
    const stored = JSON.parse(window.localStorage.getItem(KEY) || "[]") as unknown;
    return Array.isArray(stored) ? stored.filter((id): id is string => typeof id === "string").slice(0, LIMIT) : [];
  } catch {
    return [];
  }
}

export function rememberChoice(id: string) {
  try {
    window.localStorage.setItem(KEY, JSON.stringify([id, ...readRecentChoices().filter((item) => item !== id)].slice(0, LIMIT)));
  } catch {
    /* The list just stays as it was. */
  }
}

/** What was recently opened, first and under its own heading, then the rest that `listed` keeps. */
export function recentFirst<T extends { id: string; group: string }>(items: readonly T[], recent: readonly string[], heading: string, listed: (item: T) => boolean): T[] {
  const chosen = recent.flatMap((id) => {
    const item = items.find((candidate) => candidate.id === id);
    return item ? [{ ...item, group: heading }] : [];
  });
  return [...chosen, ...items.filter((item) => listed(item) && !recent.includes(item.id))];
}
