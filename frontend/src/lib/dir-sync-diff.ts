// Pure directory diff engine for desktop local <-> remote folder comparison.

export type SyncFileEntry = {
  /** Relative path within the compared directory (forward slashes). */
  rel: string;
  name: string;
  /** Full path (local: relative to granted root; remote: absolute path). */
  path: string;
  size: number;
  /** Unix timestamp in seconds. */
  modified: number;
};

export type SyncDiffStatus = "add" | "update" | "remoteOnly" | "same";

export type SyncDiffItem = {
  rel: string;
  status: SyncDiffStatus;
  local?: SyncFileEntry;
  remote?: SyncFileEntry;
};

export type SyncDiffSummary = {
  add: number;
  update: number;
  remoteOnly: number;
  same: number;
  total: number;
};

const STATUS_ORDER: Record<SyncDiffStatus, number> = {
  add: 0,
  update: 1,
  remoteOnly: 2,
  same: 3,
};

function normalizeRel(rel: string): string {
  return rel.replace(/\\/g, "/").replace(/^\/+/, "");
}

/**
 * Compares local and remote file manifests by relative path, file size, and
 * modification time (with a small default 2-second tolerance for filesystem
 * timestamp granularity differences across Windows/Linux).
 */
export function computeDirSyncDiff(
  localFiles: SyncFileEntry[],
  remoteFiles: SyncFileEntry[],
  mtimeToleranceSec = 2,
): SyncDiffItem[] {
  const localMap = new Map<string, SyncFileEntry>();
  for (const entry of localFiles) {
    const rel = normalizeRel(entry.rel || entry.name);
    if (!rel) continue;
    localMap.set(rel, { ...entry, rel });
  }

  const remoteMap = new Map<string, SyncFileEntry>();
  for (const entry of remoteFiles) {
    const rel = normalizeRel(entry.rel || entry.name);
    if (!rel) continue;
    remoteMap.set(rel, { ...entry, rel });
  }

  const seen = new Set<string>();
  const items: SyncDiffItem[] = [];

  for (const [rel, local] of localMap) {
    seen.add(rel);
    const remote = remoteMap.get(rel);
    if (!remote) {
      items.push({ rel, status: "add", local });
      continue;
    }
    const sizeChanged = local.size !== remote.size;
    const timeChanged =
      local.modified > 0 &&
      remote.modified > 0 &&
      Math.abs(local.modified - remote.modified) > mtimeToleranceSec;
    items.push({
      rel,
      status: sizeChanged || timeChanged ? "update" : "same",
      local,
      remote,
    });
  }

  for (const [rel, remote] of remoteMap) {
    if (seen.has(rel)) continue;
    items.push({ rel, status: "remoteOnly", remote });
  }

  items.sort((a, b) => {
    const diff = STATUS_ORDER[a.status] - STATUS_ORDER[b.status];
    if (diff !== 0) return diff;
    return a.rel.localeCompare(b.rel);
  });

  return items;
}

export function summarizeDirSyncDiff(items: SyncDiffItem[]): SyncDiffSummary {
  const summary: SyncDiffSummary = { add: 0, update: 0, remoteOnly: 0, same: 0, total: items.length };
  for (const item of items) {
    summary[item.status] += 1;
  }
  return summary;
}
