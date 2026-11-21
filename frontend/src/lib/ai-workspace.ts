// The workspace window (AG6): parsing the tree the panel returns, which
// language a file is, and the editor's open tabs. Kept free of React and
// CodeMirror for testing.

export type TreeEntry = { name: string; path: string; dir: boolean; link: boolean; size?: string };

/** One level of code_tree's text ("src/", "a.go  (1.2 KB)", "x →"),
 * listed under dir: folders first, then files, by name. */
export function parseTree(text: string, dir: string): TreeEntry[] {
  const base = dir && dir !== "." ? dir.replace(/\/+$/, "") + "/" : "";
  const out: TreeEntry[] = [];
  for (const raw of String(text || "").split("\n")) {
    const line = raw.trimEnd();
    if (!line || line.startsWith("…")) continue;
    let name = line;
    let isDir = false;
    let link = false;
    let size: string | undefined;
    if (name.endsWith("/")) {
      isDir = true;
      name = name.slice(0, -1);
    } else if (name.endsWith(" →")) {
      link = true;
      name = name.slice(0, -2);
    } else {
      const match = name.match(/^(.*?) {2}\(([^)]*)\)$/);
      if (match) {
        name = match[1];
        size = match[2];
      }
    }
    if (!name || name.includes("/")) continue; // only this level
    out.push({ name, path: base + name, dir: isDir, link, size });
  }
  return out.sort((a, b) => (a.dir === b.dir ? a.name.localeCompare(b.name) : a.dir ? -1 : 1));
}

export type LanguageKey = "javascript" | "typescript" | "jsx" | "tsx" | "html" | "css" | "json" | "python" | "go" | "markdown" | "yaml" | "";

/** The language pack a file needs, by its name. */
export function languageOf(path: string): LanguageKey {
  const name = path.split("/").pop()?.toLowerCase() || "";
  const ext = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : "";
  switch (ext) {
    case "js":
    case "mjs":
    case "cjs":
      return "javascript";
    case "jsx":
      return "jsx";
    case "ts":
    case "mts":
    case "cts":
      return "typescript";
    case "tsx":
      return "tsx";
    case "html":
    case "htm":
    case "vue":
    case "svelte":
      return "html";
    case "css":
    case "scss":
    case "less":
      return "css";
    case "json":
    case "jsonc":
      return "json";
    case "py":
      return "python";
    case "go":
      return "go";
    case "md":
    case "markdown":
      return "markdown";
    case "yml":
    case "yaml":
      return "yaml";
  }
  return name === "package.json" ? "json" : "";
}

export type EditorTab = {
  path: string;
  /** What is on the host, as loaded or last saved. */
  saved: string;
  /** What is in the editor. */
  text: string;
  hash: string;
  binary?: boolean;
  /** The file was not there when it was opened. */
  missing?: boolean;
};

export const isDirty = (tab: EditorTab) => tab.text !== tab.saved;

/** Opens a tab (or focuses it when it is open). */
export function openTab(tabs: EditorTab[], tab: EditorTab): EditorTab[] {
  return tabs.some((item) => item.path === tab.path) ? tabs : [...tabs, tab];
}

/** Closes a tab; returns the tabs and which one shows next. */
export function closeTab(tabs: EditorTab[], path: string, active: string): { tabs: EditorTab[]; active: string } {
  const index = tabs.findIndex((item) => item.path === path);
  if (index < 0) return { tabs, active };
  const next = tabs.filter((item) => item.path !== path);
  if (active !== path) return { tabs: next, active };
  return { tabs: next, active: next[Math.min(index, next.length - 1)]?.path || "" };
}

export function updateTab(tabs: EditorTab[], path: string, change: Partial<EditorTab>): EditorTab[] {
  return tabs.map((item) => (item.path === path ? { ...item, ...change } : item));
}

/** The URL of a preview in a new tab or frame, made absolute. */
export function previewHref(url: string, origin: string): string {
  if (/^https?:\/\//.test(url)) return url;
  return origin.replace(/\/+$/, "") + (url.startsWith("/") ? url : "/" + url);
}
