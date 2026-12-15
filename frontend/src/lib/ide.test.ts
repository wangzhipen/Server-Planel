import { describe, expect, it, vi } from "vitest";
import { browseCrumbs, byPerson, cleanPrefs, configFiles, fuzzyScore, groupHits, joinPath, movedPath, parentOf, parseBrowse, parseChanges, parseFileList, parseSearch, parseSettings, parseWorkspaces, newAIChanges, quickOpen, stripAnsi, validName, countMatches, matchesIn, searchPattern, saveDraft, loadDraft, clearDraft, draftPaths, saveSession, loadSession, runFileCommand, simpleOutline } from "./ide";

describe("ide helpers", () => {
  it("parses search lines", () => {
    const hits = parseSearch("src/a.ts:12:  const x = 1\n./b.go:3:func main() {\n--\nnot a hit\nc:d.txt:4:x:y");
    expect(hits).toEqual([
      { path: "src/a.ts", line: 12, text: "  const x = 1" },
      { path: "b.go", line: 3, text: "func main() {" },
      { path: "c:d.txt", line: 4, text: "x:y" },
    ]);
    expect(groupHits(hits).map((group) => group.path)).toEqual(["src/a.ts", "b.go", "c:d.txt"]);
  });

  it("lists files for quick open", () => {
    const files = parseFileList("src/\nsrc/main.go  (1.2 KB)\nlink →\n.server-panel/snapshots/x  (1 B)\nREADME.md  (300 B)\n…");
    expect(files).toEqual(["src/main.go", "README.md"]);
    expect(quickOpen(["src/main.go", "docs/maintenance.md", "README.md"], "main")[0]).toBe("src/main.go");
    expect(fuzzyScore("src/main.go", "zz")).toBe(0);
    expect(quickOpen(["a", "b"], "")).toEqual(["a", "b"]);
  });

  it("keeps workspaces, not worktrees, newest first", () => {
    const list = parseWorkspaces({ workspaces: [
      { id: "a", root: "/srv/a", usedAt: "2026-12-01" },
      { id: "b", root: "/srv/b", usedAt: "2026-12-05" },
      { id: "c", root: "/srv/b-wt", parentId: "b" },
      { root: "no id" },
    ] });
    expect(list.map((ws) => ws.id)).toEqual(["b", "a"]);
  });

  it("reads settings defensively", () => {
    expect(parseSettings({ runs: [{ name: "dev", command: "npm run dev", cwd: "web" }, { name: 1 }], env: [{ name: "PORT", value: 3000 }] })).toEqual({ runs: [{ name: "dev", command: "npm run dev", cwd: "web" }], env: [{ name: "PORT", value: "3000" }] });
    expect(parseSettings(null)).toEqual({ runs: [], env: [] });
  });

  it("handles paths and names", () => {
    expect(parentOf("a/b/c.ts")).toBe("a/b");
    expect(parentOf("c.ts")).toBe("");
    expect(joinPath("a", "/b.ts")).toBe("a/b.ts");
    expect(joinPath("", "b.ts")).toBe("b.ts");
    expect(validName("src/new.ts")).toBe(true);
    expect(validName("../x")).toBe(false);
    expect(validName("")).toBe(false);
    expect(movedPath("a/b/c.ts", "a/b", "x")).toBe("x/c.ts");
    expect(movedPath("a/bc.ts", "a/b", "x")).toBe("a/bc.ts");
  });

  it("strips terminal codes", () => {
    expect(stripAnsi("\x1b[32mok\x1b[0m\r\nline\rover")).toBe("ok\r\nlineover");
  });

  it("finds config files and cleans prefs", () => {
    expect(configFiles(["package.json", "src/a.ts", ".env", "deploy/nginx.conf", "a/b/c/d.conf"])).toEqual([".env", "package.json", "deploy/nginx.conf"]);
    expect(cleanPrefs({ fontSize: 40, tabSize: 3, wrap: true })).toEqual({ fontSize: 13, font: "default", tabSize: 2, wrap: true, formatOnSave: false, aiInline: false, autoSave: "off", trimTrailing: false, finalNewline: false });
    expect(cleanPrefs({ autoSave: "focus", trimTrailing: true, finalNewline: "yes" })).toMatchObject({ autoSave: "focus", trimTrailing: true, finalNewline: false });
    expect(cleanPrefs({ autoSave: "always" }).autoSave).toBe("off");
    expect(cleanPrefs({ font: "sarasa" }).font).toBe("sarasa");
    expect(cleanPrefs({ font: "comic" }).font).toBe("default");
  });
});

describe("assistant changes", () => {
  const data = { changes: [
    { id: "3", runId: "run-b", path: "src/a.ts", kind: "edit", added: 2, removed: 1, createdAt: "2026-12-06T02:00:00Z" },
    { id: "2", runId: "you-20261206", path: "src/b.ts", kind: "edit" },
    { id: "1", runId: "run-a", path: "old.ts", kind: "move", toPath: "new.ts" },
    { id: "0", runId: "run-a", path: "gone.ts", kind: "delete", reverted: true },
    { bad: true },
  ] };
  it("parses and skips broken entries", () => {
    const list = parseChanges(data);
    expect(list.map((item) => item.id)).toEqual(["3", "2", "1", "0"]);
    expect(list[2].toPath).toBe("new.ts");
    expect(byPerson(list[1])).toBe(true);
  });
  it("finds the assistant's new changes and their paths", () => {
    const { fresh, paths } = newAIChanges(parseChanges(data), new Set(["1"]));
    expect(fresh.map((item) => item.id)).toEqual(["3"]);
    expect(paths).toEqual(["src/a.ts"]);
    expect(newAIChanges(parseChanges(data), new Set()).paths).toEqual(["src/a.ts", "old.ts", "new.ts"]);
  });
});

describe("host folder browser", () => {
  it("reads a listing and skips bad entries", () => {
    const result = parseBrowse({ path: "/var/www", parent: "/var", open: true, markers: [".git"], dirs: [{ name: "shop", path: "/var/www/shop", markers: ["package.json"], open: true, enter: true }, { name: "bad", path: "relative" }], files: [{ name: "index.html", size: 12 }], truncated: false });
    expect(result.dirs).toEqual([{ name: "shop", path: "/var/www/shop", markers: ["package.json"], hidden: false, open: true, enter: true }]);
    expect(result.files).toEqual([{ name: "index.html", size: 12 }]);
    expect(result.parent).toBe("/var");
    expect(parseBrowse(null)).toMatchObject({ path: "", dirs: [], places: [], suggestions: [] });
  });
  it("splits a path into crumbs", () => {
    expect(browseCrumbs("/var/www/my site")).toEqual([{ name: "", path: "/" }, { name: "var", path: "/var" }, { name: "www", path: "/var/www" }, { name: "my site", path: "/var/www/my site" }]);
    expect(browseCrumbs("/")).toEqual([{ name: "", path: "/" }]);
  });
});

describe("search matches, drafts and the editor's helpers", () => {
  it("counts every match, not lines", () => {
    const pattern = searchPattern("result", { regex: false, matchCase: false });
    const hits = [{ path: "a.py", line: 10, text: "    result = add(result, n)" }, { path: "a.py", line: 11, text: "print(\"result\", result)" }];
    expect(countMatches(hits, pattern)).toBe(4);
    expect(matchesIn(hits[0].text, pattern!)).toEqual([{ column: 4, length: 6 }, { column: 17, length: 6 }]);
    expect(countMatches(hits, null)).toBe(2);
  });
  it("keeps drafts and the open tabs per project", () => {
    const items = new Map<string, string>();
    vi.stubGlobal("localStorage", {
      getItem: (key: string) => items.get(key) ?? null,
      setItem: (key: string, value: string) => { items.set(key, value); },
      removeItem: (key: string) => { items.delete(key); },
      key: (index: number) => [...items.keys()][index] ?? null,
      get length() { return items.size; },
    });
    saveDraft("w1", "src/a.py", { text: "x = 1", hash: "h1" });
    expect(loadDraft("w1", "src/a.py")).toMatchObject({ text: "x = 1", hash: "h1" });
    expect(draftPaths("w1")).toEqual(["src/a.py"]);
    expect(draftPaths("w2")).toEqual([]);
    clearDraft("w1", "src/a.py");
    expect(loadDraft("w1", "src/a.py")).toBeNull();
    saveSession("w1", { tabs: ["a", "b"], active: "b" });
    expect(loadSession("w1")).toEqual({ tabs: ["a", "b"], active: "b" });
    saveSession("w1", { tabs: ["a"], active: "gone" });
    expect(loadSession("w1").active).toBe("a");
  });
  it("runs a single file with the right tool", () => {
    expect(runFileCommand("src/app.py", true)?.command).toBe("python 'src/app.py'");
    expect(runFileCommand("src/app.py", false)?.command).toBe("python3 'src/app.py'");
    expect(runFileCommand("it's.sh", false)?.command).toBe("bash 'it'\\''s.sh'");
    expect(runFileCommand("README.md", false)).toBeNull();
  });
  it("finds a plain outline without a language service", () => {
    const outline = simpleOutline("class A:\n    def run(self):\n        pass\n\ndef main():\n    pass\n", "python");
    expect(outline.map((item) => [item.name, item.kind, item.line])).toEqual([["A", "class", 1], ["run", "method", 2], ["main", "function", 5]]);
    expect(simpleOutline("# Title\n## Part\n", "markdown").map((item) => [item.name, item.depth])).toEqual([["Title", 0], ["Part", 1]]);
    expect(simpleOutline("SELECT 1", "sql")).toEqual([]);
    const c = "struct ngx_s {\n};\nvoid\nngx_init(ngx_connection_t *c)\n{\n    if (x) {\n    foo(1);\n}\nstatic int add(int a, int b) {\nint helper(void);\nif (y)\nstatic int proto(int a,\n    int b);\n";
    expect(simpleOutline(c, "cpp").map((item) => [item.name, item.kind, item.line])).toEqual([["ngx_s", "type", 1], ["ngx_init", "function", 4], ["add", "function", 9]]);
  });
});

describe("quickOpen on a big project", () => {
  it("ranks 20,000 files quickly and in the same order as a full sort", () => {
    const files = Array.from({ length: 20000 }, (_, i) => `src/module${String(i % 200).padStart(3, "0")}/internal/component_${String(i).padStart(5, "0")}.ts`);
    const start = performance.now();
    const top = quickOpen(files, "comp1234");
    const took = performance.now() - start;
    const full = files.map((path) => ({ path, score: fuzzyScore(path, "comp1234") })).filter((item) => item.score > 0)
      .sort((a, b) => b.score - a.score || (a.path < b.path ? -1 : a.path > b.path ? 1 : 0)).slice(0, 50).map((item) => item.path);
    expect(top).toEqual(full);
    expect(top[0]).toContain("component_01234");
    expect(took).toBeLessThan(150);
  });
});
