import { describe, expect, it } from "vitest";
import { browseCrumbs, byPerson, cleanPrefs, configFiles, fuzzyScore, groupHits, joinPath, movedPath, parentOf, parseBrowse, parseChanges, parseFileList, parseSearch, parseSettings, parseWorkspaces, newAIChanges, quickOpen, stripAnsi, validName } from "./ide";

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
    expect(cleanPrefs({ fontSize: 40, tabSize: 3, wrap: true })).toEqual({ fontSize: 13, tabSize: 2, wrap: true, formatOnSave: false, aiInline: false });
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
