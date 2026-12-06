// The code editor (IDE): helpers kept free of React and CodeMirror for
// testing. Files, saves and terminals go through /api/v8/ide/workspaces.

export type IDEWorkspace = { id: string; hostId: string; root: string; owner: string; backend: string; deviceId?: string; usedAt?: string; git?: boolean };
export type IDERun = { name: string; command: string; cwd?: string };
export type IDEEnv = { name: string; value: string };
export type IDESettings = { runs: IDERun[]; env: IDEEnv[] };
export type SearchHit = { path: string; line: number; text: string };
export type EditorPrefs = { fontSize: number; tabSize: number; wrap: boolean; formatOnSave: boolean; aiInline: boolean };

export const ideBase = (id: string) => `/api/v8/ide/workspaces/${encodeURIComponent(id)}`;

const record = (value: unknown): Record<string, unknown> => (value && typeof value === "object" ? (value as Record<string, unknown>) : {});

/** A workspace as the server returns it. */
export function parseWorkspace(value: unknown): IDEWorkspace | null {
  const item = record(value);
  const id = typeof item.id === "string" ? item.id : "";
  if (!id) return null;
  return {
    id,
    hostId: String(item.hostId || ""),
    root: String(item.root || ""),
    owner: String(item.owner || ""),
    backend: String(item.backend || ""),
    deviceId: item.deviceId ? String(item.deviceId) : undefined,
    usedAt: item.usedAt ? String(item.usedAt) : undefined,
    git: Boolean(item.git),
  };
}

/** GET /api/v8/ai/workspaces: the folders opened before, newest first, without worktrees. */
export function parseWorkspaces(data: unknown): IDEWorkspace[] {
  const list = record(data).workspaces;
  if (!Array.isArray(list)) return [];
  return list
    .filter((item) => !record(item).parentId)
    .map(parseWorkspace)
    .filter((item): item is IDEWorkspace => Boolean(item))
    .sort((a, b) => String(b.usedAt || "").localeCompare(String(a.usedAt || "")));
}

export function parseSettings(value: unknown): IDESettings {
  const item = record(value);
  const runs = Array.isArray(item.runs) ? item.runs.map(record).filter((run) => typeof run.name === "string" && typeof run.command === "string").map((run) => ({ name: String(run.name), command: String(run.command), ...(run.cwd ? { cwd: String(run.cwd) } : {}) })) : [];
  const env = Array.isArray(item.env) ? item.env.map(record).filter((entry) => typeof entry.name === "string").map((entry) => ({ name: String(entry.name), value: String(entry.value ?? "") })) : [];
  return { runs, env };
}

/** The search's "path:line:text" lines (rg or grep -n). */
export function parseSearch(text: string): SearchHit[] {
  const out: SearchHit[] = [];
  for (const line of String(text || "").split("\n")) {
    const match = line.match(/^(.+?):(\d+):(.*)$/);
    if (!match) continue;
    out.push({ path: match[1].replace(/^\.\//, ""), line: Number(match[2]), text: match[3] });
  }
  return out;
}

/** Groups hits by file, in the order they came. */
export function groupHits(hits: SearchHit[]): Array<{ path: string; hits: SearchHit[] }> {
  const groups = new Map<string, SearchHit[]>();
  for (const hit of hits) groups.set(hit.path, [...(groups.get(hit.path) || []), hit]);
  return [...groups].map(([path, items]) => ({ path, hits: items }));
}

/** The files of a deep tree listing (code_tree with full paths), for quick open. */
export function parseFileList(text: string): string[] {
  const out: string[] = [];
  for (const raw of String(text || "").split("\n")) {
    const line = raw.trimEnd();
    if (!line || line.endsWith("/") || line.endsWith(" →") || line.startsWith("…")) continue;
    const name = line.replace(/ {2}\([^)]*\)$/, "");
    if (name.startsWith(".server-panel/")) continue;
    out.push(name);
  }
  return out;
}

/** How well query matches path, for quick open (0 = no match). Letters must
 * come in order; the file name, a run of letters and an early start score more. */
export function fuzzyScore(path: string, query: string): number {
  const q = query.trim().toLowerCase().replace(/\s+/g, "");
  if (!q) return 1;
  const p = path.toLowerCase();
  const nameStart = p.lastIndexOf("/") + 1;
  let score = 0;
  let at = -1;
  let run = 0;
  for (const char of q) {
    const found = p.indexOf(char, at + 1);
    if (found < 0) return 0;
    run = found === at + 1 ? run + 1 : 0;
    score += 1 + run * 2 + (found >= nameStart ? 2 : 0);
    at = found;
  }
  if (p.slice(nameStart).includes(q)) score += 20;
  return score + Math.max(0, 10 - (p.length - q.length) / 10);
}

export function quickOpen(files: string[], query: string, limit = 50): string[] {
  return files
    .map((path) => ({ path, score: fuzzyScore(path, query) }))
    .filter((item) => item.score > 0)
    .sort((a, b) => b.score - a.score || a.path.localeCompare(b.path))
    .slice(0, limit)
    .map((item) => item.path);
}

/** Colour and cursor codes the terminal output may carry. */
export function stripAnsi(text: string): string {
  // eslint-disable-next-line no-control-regex
  return text.replace(/\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Za-z0-9]|\r(?!\n)/g, "");
}

/** The parent folder of a workspace path ("" is the root). */
export function parentOf(path: string): string {
  const index = path.lastIndexOf("/");
  return index < 0 ? "" : path.slice(0, index);
}

export function joinPath(dir: string, name: string): string {
  const clean = name.trim().replace(/^\/+|\/+$/g, "");
  return dir ? `${dir.replace(/\/+$/, "")}/${clean}` : clean;
}

/** A new file or folder name: one or more path parts, without "..". */
export function validName(name: string): boolean {
  const clean = name.trim().replace(/^\/+|\/+$/g, "");
  if (!clean || clean.length > 255) return false;
  // eslint-disable-next-line no-control-regex
  if (/[\x00-\x1f\\]/.test(clean)) return false;
  return clean.split("/").every((part) => part !== "" && part !== "." && part !== "..");
}

/** Renames the open tabs under a moved path. */
export function movedPath(path: string, from: string, to: string): string {
  if (path === from) return to;
  return path.startsWith(from + "/") ? to + path.slice(from.length) : path;
}

export const underPath = (path: string, dir: string) => path === dir || path.startsWith(dir + "/");

/** Project files people usually configure, shown in the settings panel when present. */
export const CONFIG_FILES = [
  ".env", ".env.local", ".env.production", "package.json", "tsconfig.json", "vite.config.ts", "docker-compose.yml", "docker-compose.yaml", "compose.yaml", "Dockerfile",
  "nginx.conf", "Makefile", "go.mod", "requirements.txt", "pyproject.toml", "Cargo.toml", "composer.json", "application.yml", "application.properties", "config.yaml", "config.yml", "config.json", ".editorconfig", ".gitignore",
];

export function configFiles(files: string[]): string[] {
  const set = new Set(files);
  const top = CONFIG_FILES.filter((name) => set.has(name));
  const nested = files.filter((path) => path.includes("/") && /(^|\/)(\.env(\.[\w-]+)?|docker-compose\.ya?ml|nginx\.conf|[\w.-]+\.conf)$/.test(path) && path.split("/").length <= 3);
  return [...top, ...nested.filter((path) => !top.includes(path))].slice(0, 30);
}

const PREFS_KEY = "sp.ide.prefs";
export const DEFAULT_PREFS: EditorPrefs = { fontSize: 13, tabSize: 2, wrap: false, formatOnSave: false, aiInline: false };

export function cleanPrefs(value: unknown): EditorPrefs {
  const item = record(value);
  const fontSize = Number(item.fontSize);
  const tabSize = Number(item.tabSize);
  return {
    fontSize: Number.isFinite(fontSize) && fontSize >= 10 && fontSize <= 24 ? Math.round(fontSize) : DEFAULT_PREFS.fontSize,
    tabSize: [2, 4, 8].includes(tabSize) ? tabSize : DEFAULT_PREFS.tabSize,
    wrap: typeof item.wrap === "boolean" ? item.wrap : DEFAULT_PREFS.wrap,
    formatOnSave: typeof item.formatOnSave === "boolean" ? item.formatOnSave : DEFAULT_PREFS.formatOnSave,
    aiInline: typeof item.aiInline === "boolean" ? item.aiInline : DEFAULT_PREFS.aiInline,
  };
}

export function loadPrefs(): EditorPrefs {
  try {
    return cleanPrefs(JSON.parse(localStorage.getItem(PREFS_KEY) || "{}"));
  } catch {
    return DEFAULT_PREFS;
  }
}

export function savePrefs(prefs: EditorPrefs) {
  try {
    localStorage.setItem(PREFS_KEY, JSON.stringify(cleanPrefs(prefs)));
  } catch {
    /* no storage */
  }
}

const LAST_KEY = "sp.ide.last";

export function lastWorkspace(): string {
  try {
    return localStorage.getItem(LAST_KEY) || "";
  } catch {
    return "";
  }
}

export function rememberWorkspace(id: string) {
  try {
    if (id) localStorage.setItem(LAST_KEY, id);
    else localStorage.removeItem(LAST_KEY);
  } catch {
    /* no storage */
  }
}

/** The folder's name, for the title. */
export const folderLabel = (root: string) => root.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || root;

/** A change the assistant (or the person, run "you-…") made in the workspace. */
export type IDEChange = { id: string; runId: string; path: string; kind: string; toPath?: string; added: number; removed: number; createdAt: string; reverted: boolean };

/** GET /api/v8/ai/workspaces/{id}/changes, newest first. */
export function parseChanges(data: unknown): IDEChange[] {
  const list = record(data).changes;
  if (!Array.isArray(list)) return [];
  return list.map(record).filter((item) => typeof item.id === "string" && typeof item.path === "string").map((item) => ({
    id: String(item.id),
    runId: String(item.runId || ""),
    path: String(item.path),
    kind: String(item.kind || "edit"),
    ...(item.toPath ? { toPath: String(item.toPath) } : {}),
    added: Number(item.added) || 0,
    removed: Number(item.removed) || 0,
    createdAt: String(item.createdAt || ""),
    reverted: Boolean(item.reverted),
  }));
}

/** The person's own saves and file operations, not the assistant's. */
export const byPerson = (change: Pick<IDEChange, "runId">) => change.runId.startsWith("you-");

/** The assistant's changes not seen before, and every path they touched. */
export function newAIChanges(changes: IDEChange[], seen: Set<string>): { fresh: IDEChange[]; paths: string[] } {
  const fresh = changes.filter((change) => !seen.has(change.id) && !byPerson(change) && !change.reverted);
  const paths = new Set<string>();
  for (const change of fresh) {
    paths.add(change.path);
    if (change.toPath) paths.add(change.toPath);
  }
  return { fresh, paths: [...paths] };
}

/** The pattern search and replace use: the text as typed, or a regular
 * expression; null when the expression does not compile. */
export function searchPattern(query: string, options: { regex: boolean; matchCase: boolean }): RegExp | null {
  if (!query) return null;
  try {
    return new RegExp(options.regex ? query : query.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), options.matchCase ? "gu" : "giu");
  } catch {
    return null;
  }
}

/** Every match of pattern in text replaced; with a regular expression, $1…
 * in the replacement are its groups. */
export function replaceAllIn(text: string, pattern: RegExp, replacement: string, regex: boolean): { text: string; count: number } {
  let count = 0;
  const next = text.replace(pattern, (...args) => {
    count++;
    if (!regex) return replacement;
    const offset = args.findIndex((value, index) => index > 0 && typeof value === "number");
    const groups = args.slice(1, offset) as Array<string | undefined>;
    return replacement.replace(/\$(\d+|&)/g, (whole, which: string) => (which === "&" ? String(args[0]) : groups[Number(which) - 1] ?? whole));
  });
  return { text: next, count };
}

/** A folder in the host browser (GET /api/v8/ide/hosts/{id}/dirs). */
export type BrowseEntry = { name: string; path: string; markers: string[]; hidden: boolean; open: boolean; enter: boolean };
/** A listing; path "" is the start page (common places and suggestions). */
export type BrowseResult = { path: string; parent: string; open: boolean; markers: string[]; dirs: BrowseEntry[]; files: { name: string; size: number }[]; truncated: boolean; places: string[]; suggestions: BrowseEntry[] };

const strings = (value: unknown) => (Array.isArray(value) ? value.filter((item): item is string => typeof item === "string") : []);

function parseEntry(value: unknown): BrowseEntry | null {
  const item = record(value);
  if (typeof item.path !== "string" || !item.path.startsWith("/")) return null;
  return { name: String(item.name || item.path), path: item.path, markers: strings(item.markers), hidden: Boolean(item.hidden), open: Boolean(item.open), enter: item.enter !== false };
}

export function parseBrowse(value: unknown): BrowseResult {
  const item = record(value);
  const entries = (list: unknown) => (Array.isArray(list) ? list.map(parseEntry).filter((entry): entry is BrowseEntry => Boolean(entry)) : []);
  const files = Array.isArray(item.files) ? item.files.map(record).filter((file) => typeof file.name === "string").map((file) => ({ name: String(file.name), size: Number(file.size) || 0 })) : [];
  return {
    path: typeof item.path === "string" ? item.path : "",
    parent: typeof item.parent === "string" ? item.parent : "",
    open: Boolean(item.open),
    markers: strings(item.markers),
    dirs: entries(item.dirs),
    files,
    truncated: Boolean(item.truncated),
    places: strings(item.places),
    suggestions: entries(item.suggestions),
  };
}

/** The breadcrumb of an absolute path: "/" (named by the caller), then each folder. */
export function browseCrumbs(path: string): { name: string; path: string }[] {
  const out = [{ name: "", path: "/" }];
  let at = "";
  for (const part of path.split("/").filter(Boolean)) {
    at += "/" + part;
    out.push({ name: part, path: at });
  }
  return out;
}
