// Helpers for the file manager's recycle bin, edit history, bulk
// permissions and favourite folders.

export type DiffLine = { kind: "same" | "add" | "remove"; text: string; oldLine?: number; newLine?: number };

const MAX_DIFF_CELLS = 4_000_000;

// lineDiff compares two texts line by line (longest common subsequence).
// Texts too large to compare fully are shown as a whole replacement.
export function lineDiff(before: string, after: string): DiffLine[] {
  const a = before.split("\n");
  const b = after.split("\n");
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let endA = a.length;
  let endB = b.length;
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) { endA--; endB--; }
  const head: DiffLine[] = a.slice(0, start).map((text, index) => ({ kind: "same", text, oldLine: index + 1, newLine: index + 1 }));
  const tail: DiffLine[] = a.slice(endA).map((text, index) => ({ kind: "same", text, oldLine: endA + index + 1, newLine: endB + index + 1 }));
  const midA = a.slice(start, endA);
  const midB = b.slice(start, endB);
  const middle: DiffLine[] = [];
  if (midA.length * midB.length > MAX_DIFF_CELLS) {
    midA.forEach((text, index) => middle.push({ kind: "remove", text, oldLine: start + index + 1 }));
    midB.forEach((text, index) => middle.push({ kind: "add", text, newLine: start + index + 1 }));
    return [...head, ...middle, ...tail];
  }
  const rows = midA.length + 1;
  const cols = midB.length + 1;
  const table = new Uint32Array(rows * cols);
  for (let i = midA.length - 1; i >= 0; i--) {
    for (let j = midB.length - 1; j >= 0; j--) {
      table[i * cols + j] = midA[i] === midB[j] ? table[(i + 1) * cols + j + 1] + 1 : Math.max(table[(i + 1) * cols + j], table[i * cols + j + 1]);
    }
  }
  let i = 0;
  let j = 0;
  while (i < midA.length || j < midB.length) {
    if (i < midA.length && j < midB.length && midA[i] === midB[j]) {
      middle.push({ kind: "same", text: midA[i], oldLine: start + i + 1, newLine: start + j + 1 });
      i++; j++;
    } else if (j < midB.length && (i === midA.length || table[i * cols + j + 1] >= table[(i + 1) * cols + j])) {
      middle.push({ kind: "add", text: midB[j], newLine: start + j + 1 });
      j++;
    } else {
      middle.push({ kind: "remove", text: midA[i], oldLine: start + i + 1 });
      i++;
    }
  }
  return [...head, ...middle, ...tail];
}

// foldDiff keeps changed lines with `context` lines around them and
// replaces longer unchanged runs with a single marker (null).
export function foldDiff(lines: DiffLine[], context = 3): (DiffLine | null)[] {
  const keep = new Array<boolean>(lines.length).fill(false);
  lines.forEach((line, index) => {
    if (line.kind === "same") return;
    for (let k = Math.max(0, index - context); k <= Math.min(lines.length - 1, index + context); k++) keep[k] = true;
  });
  const out: (DiffLine | null)[] = [];
  lines.forEach((line, index) => {
    if (keep[index]) out.push(line);
    else if (out[out.length - 1] !== null) out.push(null);
  });
  return out;
}

export function diffStats(lines: DiffLine[]) {
  return { added: lines.filter((line) => line.kind === "add").length, removed: lines.filter((line) => line.kind === "remove").length };
}

const OCTAL = /^[0-7]{3,4}$/;
const SYMBOLIC = /^[ugoa]*[-+=][rwxXst]*(,[ugoa]*[-+=][rwxXst]*)*$/;
const ACCOUNT = /^([a-z_][a-z0-9_.-]{0,31}\$?|[0-9]{1,10})$/;

// permissionsError mirrors the panel's checks so mistakes show before sending.
export function permissionsError(mode: string, owner: string, group: string): string {
  const m = mode.trim();
  const o = owner.trim();
  const g = group.trim();
  if (!m && !o && !g) return "empty";
  if (m && !OCTAL.test(m) && !SYMBOLIC.test(m)) return "mode";
  if (o && !ACCOUNT.test(o)) return "owner";
  if (g && !ACCOUNT.test(g)) return "group";
  return "";
}

// A path is handled by the panel's Linux tools when it is absolute POSIX.
export function linuxPath(path: string) {
  return path.startsWith("/");
}

export function isLinuxHost(os: unknown) {
  return !/windows/i.test(String(os || ""));
}

const FAVOURITES_KEY = "server-panel:file-favourites";
const MAX_FAVOURITES = 30;

function readAll(): Record<string, string[]> {
  try {
    const parsed = JSON.parse(localStorage.getItem(FAVOURITES_KEY) || "{}");
    return parsed && typeof parsed === "object" && !Array.isArray(parsed) ? parsed : {};
  } catch {
    return {};
  }
}

export function loadFavourites(hostId: string): string[] {
  const value = readAll()[hostId];
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : [];
}

export function toggleFavourite(hostId: string, folder: string): string[] {
  const all = readAll();
  const current = Array.isArray(all[hostId]) ? all[hostId] : [];
  const next = current.includes(folder) ? current.filter((item) => item !== folder) : [...current, folder].slice(-MAX_FAVOURITES);
  all[hostId] = next;
  try {
    localStorage.setItem(FAVOURITES_KEY, JSON.stringify(all));
  } catch {
    // Storage may be blocked; the list still works for this visit.
  }
  return next;
}

export function folderLabel(folder: string) {
  const trimmed = folder.replace(/[\\/]+$/, "");
  const name = trimmed.split(/[\\/]/).pop();
  return name || folder;
}
