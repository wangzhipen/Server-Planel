// Folders dropped from the desktop: every file inside, with the folder it sits
// in relative to the drop (empty for a file dropped on its own). The browser
// hands folders over as FileSystemEntry trees; their entries must be taken
// while the drop event runs, so takeDropEntries is called first, synchronously.

export type DroppedFile = { file: File; dir: string };

export class DropTooLargeError extends Error {
  constructor(public readonly limit: number) {
    super(`more than ${limit} files`);
  }
}

export function takeDropEntries(items: DataTransferItem[]): FileSystemEntry[] {
  return items.map((item) => item.webkitGetAsEntry?.()).filter((entry): entry is FileSystemEntry => Boolean(entry));
}

export function hasFolder(entries: FileSystemEntry[]): boolean {
  return entries.some((entry) => entry.isDirectory);
}

function readBatch(reader: FileSystemDirectoryReader): Promise<FileSystemEntry[]> {
  return new Promise((resolve, reject) => reader.readEntries(resolve, reject));
}

function fileOf(entry: FileSystemFileEntry): Promise<File> {
  return new Promise((resolve, reject) => entry.file(resolve, reject));
}

/** Walks the dropped entries; folders are listed in dirs even when empty. */
export async function collectDropped(entries: FileSystemEntry[], limit = 5000): Promise<{ files: DroppedFile[]; dirs: string[] }> {
  const files: DroppedFile[] = [];
  const dirs: string[] = [];
  const walk = async (entry: FileSystemEntry, dir: string) => {
    if (entry.isFile) {
      if (files.length >= limit) throw new DropTooLargeError(limit);
      files.push({ file: await fileOf(entry as FileSystemFileEntry), dir });
      return;
    }
    if (!entry.isDirectory) return;
    const here = dir ? `${dir}/${entry.name}` : entry.name;
    dirs.push(here);
    const reader = (entry as FileSystemDirectoryEntry).createReader();
    // readEntries hands back at most about 100 entries per call.
    for (;;) {
      const batch = await readBatch(reader);
      if (!batch.length) break;
      for (const child of batch) await walk(child, here);
    }
  };
  for (const entry of entries) await walk(entry, "");
  return { files, dirs };
}
