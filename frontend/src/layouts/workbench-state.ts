export function addWorkbenchPath(paths: readonly string[], path: string) {
  return paths.includes(path) ? [...paths] : [...paths, path];
}

// Pages stay mounted (terminal and editor state survive switching back) but
// only the most recent few are kept; a browser has no visible tab strip. The
// Windows client shows real tabs and manages them in lib/desktop.ts instead.
export const WORKBENCH_KEEP_ALIVE = 5;

export function recentWorkbenchPaths(paths: readonly string[], path: string, limit = WORKBENCH_KEEP_ALIVE) {
  const next = paths.filter((item) => item !== path);
  next.push(path);
  return next.slice(Math.max(0, next.length - limit));
}

export function reorderWorkbenchPaths(
  paths: readonly string[],
  source: string,
  target: string,
) {
  const next = [...paths];
  const from = next.indexOf(source);
  const to = next.indexOf(target);
  if (from < 0 || to < 0 || from === to) return next;
  next.splice(to, 0, ...next.splice(from, 1));
  return next;
}

export function closeWorkbenchPath(
  paths: readonly string[],
  closing: string,
  active: string,
) {
  const next = paths.filter((path) => path !== closing);
  if (closing !== active) return { paths: next, nextActive: active };
  const index = paths.indexOf(closing);
  return {
    paths: next.length ? next : ["/"],
    nextActive: next[Math.max(0, index - 1)] || next[0] || "/",
  };
}

export function clampWorkbenchSplitRatio(value: number) {
  if (!Number.isFinite(value)) return 0.5;
  return Math.min(0.8, Math.max(0.2, value));
}

/** Keep both panes visible when focus moves between the two split routes. */
export function focusWorkbenchPath(active: string, split: string, next: string) {
  if (!split || next !== split || next === active)
    return { activePath: next, splitPath: split };
  return { activePath: next, splitPath: active };
}
