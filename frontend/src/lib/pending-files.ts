// Work handed from another page to a host's file manager: open a path there,
// and optionally upload files into it. The file manager may already be open
// in a workbench tab, so this travels by event rather than by URL.

export const PENDING_FILES_EVENT = "server-panel:pending-files";

export type PendingFiles = { hostId: string; path: string; files?: File[]; entries?: FileSystemEntry[] };

let pending: PendingFiles | null = null;

export function queueFiles(request: PendingFiles) {
  pending = request;
  window.dispatchEvent(new Event(PENDING_FILES_EVENT));
}

export function peekFiles(hostId: string): PendingFiles | null {
  return pending && pending.hostId === hostId ? pending : null;
}

export function takeFiles(hostId: string): PendingFiles | null {
  const value = peekFiles(hostId);
  if (value) pending = null;
  return value;
}

export function parentPath(path: string): string {
  const trimmed = path.replace(/\/+$/, "");
  const cut = trimmed.lastIndexOf("/");
  return cut <= 0 ? "/" : trimmed.slice(0, cut);
}

/**
 * Absolute Linux paths in a line of terminal output, with where each starts.
 * A trailing ":line" or ":line:col" (compiler output) and closing punctuation
 * are left out; URLs are not paths.
 */
export function findPaths(text: string): { start: number; path: string }[] {
  const found: { start: number; path: string }[] = [];
  const pattern = /(^|[\s'"=(\[<,])((?:[A-Za-z]:\\[^\s'"<>|;,]+)|(?:\/[\w.@+~-]+(?:\/[\w.@+~-]*)*))/g;
  for (let match = pattern.exec(text); match; match = pattern.exec(text)) {
    let path = match[2].replace(/[.,]+$/, "");
    path = path.replace(/:\d+(?::\d+)?$/, "");
    if (path.length < 2) continue;
    found.push({ start: match.index + match[1].length, path });
  }
  return found;
}
