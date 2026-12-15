// The code editor's navigation and text helpers: line endings, cleaning on
// save, back and forward through places, recently opened and closed files,
// and what the quick-open box is asked for (a file, a line, a symbol or a
// command).

/** How a file ends its lines. "mixed" files are shown and saved with LF
 * once edited. */
export type LineEnding = "lf" | "crlf" | "mixed";

export function lineEnding(text: string): LineEnding {
  const crlf = (text.match(/\r\n/g) || []).length;
  if (crlf === 0) return "lf";
  const all = (text.match(/\n/g) || []).length;
  return all === crlf ? "crlf" : "mixed";
}

/** The text with every line ending turned into one kind. */
export function withLineEnding(text: string, ending: "lf" | "crlf"): string {
  const lf = text.replace(/\r\n?/g, "\n");
  return ending === "crlf" ? lf.replace(/\n/g, "\r\n") : lf;
}

/** Spaces and tabs at line ends removed, and/or exactly one final newline,
 * keeping the file's own line ending. */
export function cleanOnSave(text: string, options: { trimTrailing: boolean; finalNewline: boolean }): string {
  if (!options.trimTrailing && !options.finalNewline) return text;
  const eol = lineEnding(text) === "crlf" ? "\r\n" : "\n";
  let out = text;
  if (options.trimTrailing) out = out.replace(/[ \t]+(?=\r?\n|$)/g, "");
  if (options.finalNewline && out.length > 0) out = out.replace(/(\r?\n)*$/, "") + eol;
  return out;
}

/** A place in a file, for back and forward (1-based). */
export type NavPlace = { path: string; line: number; column: number };

export type NavHistory = { back: NavPlace[]; forward: NavPlace[] };

export const EMPTY_HISTORY: NavHistory = { back: [], forward: [] };

const NAV_LIMIT = 50;

/** Leaving `from` for another place: from goes on the back list (unless it
 * is the same line of the same file as the last one), forward is cleared. */
export function navLeave(history: NavHistory, from: NavPlace | null): NavHistory {
  if (!from || !from.path) return history;
  const last = history.back[history.back.length - 1];
  if (last && last.path === from.path && Math.abs(last.line - from.line) < 3) return { back: [...history.back.slice(0, -1), from], forward: [] };
  return { back: [...history.back, from].slice(-NAV_LIMIT), forward: [] };
}

/** One step back (or forward) from `here`: where to go and the new lists,
 * or null when there is nowhere to go. Places in files that are gone are
 * skipped by `exists`. */
export function navStep(history: NavHistory, here: NavPlace | null, direction: "back" | "forward", exists: (path: string) => boolean = () => true): { to: NavPlace; history: NavHistory } | null {
  const from = direction === "back" ? [...history.back] : [...history.forward];
  const other = direction === "back" ? [...history.forward] : [...history.back];
  while (from.length > 0) {
    const to = from.pop() as NavPlace;
    if (!exists(to.path)) continue;
    if (here && here.path) other.push(here);
    const trimmed = other.slice(-NAV_LIMIT);
    return { to, history: direction === "back" ? { back: from, forward: trimmed } : { back: trimmed, forward: from } };
  }
  return null;
}

/** Paths renamed or deleted: places follow a move and drop a delete. */
export function navMoved(history: NavHistory, from: string, to: string | null): NavHistory {
  const fix = (list: NavPlace[]) => list.flatMap((place) => {
    if (place.path !== from && !place.path.startsWith(from + "/")) return [place];
    return to === null ? [] : [{ ...place, path: to + place.path.slice(from.length) }];
  });
  return { back: fix(history.back), forward: fix(history.forward) };
}

const RECENT_LIMIT = 30;
const recentKey = (workspaceId: string) => `sp.ide.recent.${workspaceId}`;

/** Files opened in a project, newest first. */
export function loadRecent(workspaceId: string): string[] {
  try {
    const value = JSON.parse(localStorage.getItem(recentKey(workspaceId)) || "[]") as unknown;
    return Array.isArray(value) ? value.filter((item): item is string => typeof item === "string" && item !== "").slice(0, RECENT_LIMIT) : [];
  } catch {
    return [];
  }
}

export function addRecent(list: string[], path: string): string[] {
  return [path, ...list.filter((item) => item !== path)].slice(0, RECENT_LIMIT);
}

export function saveRecent(workspaceId: string, list: string[]) {
  try { localStorage.setItem(recentKey(workspaceId), JSON.stringify(list.slice(0, RECENT_LIMIT))); } catch { /* no storage */ }
}

/** Closed tabs, for Ctrl+Shift+T: the last one closed comes back first. */
export function pushClosed(list: string[], paths: string[]): string[] {
  const out = list.filter((item) => !paths.includes(item));
  return [...out, ...paths].slice(-20);
}

/** What the quick-open box is asked for: ">" a command, ":" a line (and
 * column), "@" a symbol in the open file, otherwise a file. */
export type QuickQuery =
  | { mode: "file"; text: string }
  | { mode: "command"; text: string }
  | { mode: "line"; line: number | null; column: number | null }
  | { mode: "symbol"; text: string };

export function parseQuickQuery(query: string): QuickQuery {
  if (query.startsWith(">")) return { mode: "command", text: query.slice(1).trim() };
  if (query.startsWith("@")) return { mode: "symbol", text: query.slice(1).trim() };
  if (query.startsWith(":")) {
    const match = query.slice(1).trim().match(/^(\d+)(?:[:,](\d+))?$/);
    return { mode: "line", line: match ? Number(match[1]) : null, column: match && match[2] ? Number(match[2]) : null };
  }
  return { mode: "file", text: query };
}

/** Commands, symbols and the like matched by words in any order: every word
 * of the query appears in the label (or its keywords). */
export function matchWords(label: string, query: string): boolean {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  const haystack = label.toLowerCase();
  return words.every((word) => haystack.includes(word));
}

/** Breadcrumb parts of a path: each folder with the path up to it. */
export function crumbs(path: string): Array<{ name: string; path: string; dir: boolean }> {
  const parts = path.split("/").filter(Boolean);
  return parts.map((name, index) => ({ name, path: parts.slice(0, index + 1).join("/"), dir: index < parts.length - 1 }));
}

/** The symbol the cursor is in: the last one starting at or above the line
 * (symbols in file order). */
export function symbolAt<T extends { line: number; depth: number }>(symbols: T[], line: number): T[] {
  const chain: T[] = [];
  for (const symbol of symbols) {
    if (symbol.line > line) break;
    while (chain.length > 0 && chain[chain.length - 1].depth >= symbol.depth) chain.pop();
    chain.push(symbol);
  }
  return chain;
}

/** How the editor saves by itself. */
export type AutoSave = "off" | "delay" | "focus";

export const AUTO_SAVE_DELAY = 1_000;

/** Whether a path is a Markdown file that can be previewed. */
export const isMarkdown = (path: string) => /\.(md|markdown|mdx)$/i.test(path);
