import { describe, expect, it } from "vitest";
import { closeTab, isDirty, languageName, languageOf, openTab, parseTree, previewHref, updateTab, type EditorTab } from "@/lib/ai-workspace";

describe("workspace window", () => {
  it("reads one level of the tree, folders first", () => {
    const entries = parseTree("src/\nREADME.md  (1.2 KB)\nnode →\nsrc/app.ts  (10 B)\na.go  (3 B)\n", "");
    expect(entries.map((entry) => entry.path)).toEqual(["src", "a.go", "node", "README.md"]);
    expect(entries[0].dir).toBe(true);
    expect(entries.find((entry) => entry.name === "node")?.link).toBe(true);
    expect(entries.find((entry) => entry.name === "README.md")?.size).toBe("1.2 KB");
    expect(parseTree("main.go  (5 B)", "cmd/api").map((entry) => entry.path)).toEqual(["cmd/api/main.go"]);
  });

  it("picks the language pack by file name", () => {
    expect(languageOf("src/App.tsx")).toBe("tsx");
    expect(languageOf("server/main.go")).toBe("go");
    expect(languageOf("a/b.yml")).toBe("yaml");
    expect(languageOf("Makefile")).toBe("shell");
    expect(languageOf("vite.config.mts")).toBe("typescript");
    expect(languageOf("notes.txt")).toBe("");
  });

  it("knows many languages", () => {
    expect(languageOf("src/Main.java")).toBe("java");
    expect(languageOf("app/Http/Kernel.php")).toBe("php");
    expect(languageOf("src/lib.rs")).toBe("rust");
    expect(languageOf("a/b.cpp")).toBe("cpp");
    expect(languageOf("db/init.sql")).toBe("sql");
    expect(languageOf("Program.cs")).toBe("csharp");
    expect(languageOf("deploy/Dockerfile")).toBe("dockerfile");
    expect(languageOf("Dockerfile.prod")).toBe("dockerfile");
    expect(languageOf(".env.production")).toBe("shell");
    expect(languageOf("conf/nginx.conf")).toBe("nginx");
    expect(languageOf("Cargo.toml")).toBe("toml");
    expect(languageOf("run.ps1")).toBe("powershell");
    expect(languageOf("App.vue")).toBe("vue");
    expect(languageName(languageOf("x.kt"))).toBe("Kotlin");
    expect(languageName("")).toBe("Text");
  });

  it("keeps editor tabs", () => {
    const tab = (path: string): EditorTab => ({ path, saved: "a", text: "a", hash: "h" });
    let tabs = openTab(openTab([], tab("a.go")), tab("b.go"));
    tabs = openTab(tabs, tab("a.go"));
    expect(tabs.map((item) => item.path)).toEqual(["a.go", "b.go"]);
    tabs = updateTab(tabs, "b.go", { text: "changed" });
    expect(isDirty(tabs[1])).toBe(true);
    expect(isDirty(tabs[0])).toBe(false);
    const closed = closeTab(tabs, "b.go", "b.go");
    expect(closed.active).toBe("a.go");
    expect(closeTab(closed.tabs, "a.go", "a.go").active).toBe("");
    expect(closeTab(tabs, "a.go", "b.go").active).toBe("b.go");
  });

  it("makes preview links absolute", () => {
    expect(previewHref("/ai-preview/abc/", "https://panel:8443")).toBe("https://panel:8443/ai-preview/abc/");
    expect(previewHref("http://x/y", "https://panel")).toBe("http://x/y");
  });
});
