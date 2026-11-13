// The file manager's local pane in the Windows client: folders the person
// shared with it, and the drag formats between it and the remote list.

export type LocalRoot = { id: string; name: string; path: string };
export type LocalEntry = { name: string; path: string; dir: boolean; size: number; modified: number };
export type RemoteDrag = { path: string; name: string; size?: number };

export const LOCAL_DRAG = "application/x-server-panel-local";
export const REMOTE_DRAG = "application/x-server-panel-remote";
/** The panel a remote drag came from: each panel the client connects to has
 * its own origin, and files of one panel never go to another's (plan CA9). */
export const DRAG_ORIGIN = "application/x-server-panel-origin";

export function markDragOrigin(data: { setData(type: string, value: string): void }, origin = window.location.origin) {
  data.setData(DRAG_ORIGIN, origin);
}

/** A remote drag from this panel; one with no origin or another panel's is not. */
export function fromThisPanel(data: { getData(type: string): string }, origin = window.location.origin) {
  return data.getData(DRAG_ORIGIN) === origin;
}

export function localParent(dir: string): string {
  const cut = dir.lastIndexOf("/");
  return cut <= 0 ? "" : dir.slice(0, cut);
}

/** Reads a file of a shared folder, to upload it. */
export async function readLocalFile(root: string, entry: LocalEntry): Promise<File> {
  const response = await fetch(`/__local/file?root=${encodeURIComponent(root)}&path=${encodeURIComponent(entry.path)}`, { credentials: "same-origin" });
  if (!response.ok) throw new Error((await response.text()) || response.statusText);
  const blob = await response.blob();
  return new File([blob], entry.name, { lastModified: entry.modified * 1000 });
}

export function parseLocalDrag(raw: string): { root: string; entry: LocalEntry } | null {
  try {
    const value = JSON.parse(raw) as { root?: unknown; entry?: Partial<LocalEntry> };
    if (typeof value.root !== "string" || !value.entry || typeof value.entry.path !== "string" || typeof value.entry.name !== "string" || value.entry.dir) return null;
    return { root: value.root, entry: { name: value.entry.name, path: value.entry.path, dir: false, size: Number(value.entry.size) || 0, modified: Number(value.entry.modified) || 0 } };
  } catch {
    return null;
  }
}
