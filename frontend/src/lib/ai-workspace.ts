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

export type LanguageKey =
  | "javascript" | "typescript" | "jsx" | "tsx" | "html" | "css" | "json" | "python" | "go" | "markdown" | "yaml"
  | "java" | "kotlin" | "csharp" | "scala" | "dart" | "php" | "rust" | "cpp" | "sql" | "xml" | "shell" | "powershell" | "dockerfile" | "nginx"
  | "toml" | "properties" | "ruby" | "lua" | "perl" | "r" | "swift" | "diff" | "protobuf" | "groovy" | "haskell" | "erlang" | "elixir" | "clojure" | "vue" | "";

const BY_EXT: Record<string, LanguageKey> = {
  js: "javascript", mjs: "javascript", cjs: "javascript", jsx: "jsx", ts: "typescript", mts: "typescript", cts: "typescript", tsx: "tsx",
  html: "html", htm: "html", vue: "vue", svelte: "html", css: "css", scss: "css", less: "css", json: "json", jsonc: "json", json5: "json",
  py: "python", pyw: "python", go: "go", md: "markdown", markdown: "markdown", yml: "yaml", yaml: "yaml",
  java: "java", kt: "kotlin", kts: "kotlin", cs: "csharp", scala: "scala", dart: "dart", php: "php", phtml: "php", rs: "rust",
  c: "cpp", h: "cpp", cc: "cpp", cpp: "cpp", cxx: "cpp", hpp: "cpp", hh: "cpp", m: "cpp", sql: "sql",
  xml: "xml", svg: "xml", xsd: "xml", xsl: "xml", pom: "xml", plist: "xml", csproj: "xml",
  sh: "shell", bash: "shell", zsh: "shell", ksh: "shell", env: "shell", ps1: "powershell", psm1: "powershell",
  dockerfile: "dockerfile", conf: "nginx", toml: "toml", ini: "properties", cfg: "properties", properties: "properties", service: "properties", timer: "properties",
  rb: "ruby", rake: "ruby", gemspec: "ruby", lua: "lua", pl: "perl", pm: "perl", r: "r", swift: "swift", diff: "diff", patch: "diff",
  proto: "protobuf", groovy: "groovy", gradle: "groovy", hs: "haskell", erl: "erlang", ex: "elixir", exs: "elixir", clj: "clojure", cljs: "clojure",
};

const BY_NAME: Record<string, LanguageKey> = {
  "package.json": "json", dockerfile: "dockerfile", containerfile: "dockerfile", makefile: "shell", gnumakefile: "shell", gemfile: "ruby", rakefile: "ruby",
  jenkinsfile: "groovy", ".bashrc": "shell", ".profile": "shell", ".zshrc": "shell", ".gitignore": "shell", ".dockerignore": "shell", ".editorconfig": "properties",
  "nginx.conf": "nginx", "cargo.lock": "toml", "pipfile": "toml", "go.mod": "go", "go.sum": "",
};

/** The language pack a file needs, by its name. */
export function languageOf(path: string): LanguageKey {
  const name = path.split("/").pop()?.toLowerCase() || "";
  if (name in BY_NAME) return BY_NAME[name];
  if (name.startsWith(".env")) return "shell";
  if (name.startsWith("dockerfile.") || name.endsWith(".dockerfile")) return "dockerfile";
  const ext = name.includes(".") ? name.slice(name.lastIndexOf(".") + 1) : "";
  return BY_EXT[ext] || "";
}

/** A short name for the status bar. */
export function languageName(key: LanguageKey): string {
  const names: Partial<Record<LanguageKey, string>> = { javascript: "JavaScript", typescript: "TypeScript", jsx: "JSX", tsx: "TSX", html: "HTML", css: "CSS", json: "JSON", python: "Python", go: "Go", markdown: "Markdown", yaml: "YAML", java: "Java", kotlin: "Kotlin", csharp: "C#", scala: "Scala", dart: "Dart", php: "PHP", rust: "Rust", cpp: "C/C++", sql: "SQL", xml: "XML", shell: "Shell", powershell: "PowerShell", dockerfile: "Dockerfile", nginx: "Nginx", toml: "TOML", properties: "INI", ruby: "Ruby", lua: "Lua", perl: "Perl", r: "R", swift: "Swift", diff: "Diff", protobuf: "Protobuf", groovy: "Groovy", haskell: "Haskell", erlang: "Erlang", elixir: "Elixir", clojure: "Clojure", vue: "Vue" };
  return names[key] || "Text";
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
