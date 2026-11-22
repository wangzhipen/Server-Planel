import { describe, expect, it } from "vitest";
import { changeIdsByWorkspace, EMPTY_PANEL, panelChecklist, panelOpenByDefault, panelTick, parsePanel, runElapsedMs, panelBrowser, parseTerminals, parseTerminalRead, appendTerminal, TERMINAL_KEEP, parseProjectMemory } from "@/lib/ai-side-panel";

const raw = {
  success: true,
  panel: {
    run: { id: "r2", title: "Build the shop", status: "running", steps: 12, waiting: 0, tokens: 1200, startedAt: "2026-11-21T10:00:00Z", updatedAt: "2026-11-21T10:30:00Z", live: true, todo: { items: [{ title: "Read", status: "done" }, { title: "Write", status: "in_progress" }] } },
    runs: 2,
    compactions: 1,
    files: [
      { workspaceId: "ws1", path: "src/App.tsx", kind: "M", added: 120, removed: 14, changeIds: ["a", "b"], updatedAt: "2" },
      { workspaceId: "ws1", path: "server/api.go", kind: "A", added: 210, removed: 0, changeIds: ["c"], updatedAt: "1" },
      { workspaceId: "ws2", path: "old.js", kind: "X", added: 0, removed: 44, changeIds: ["d"], updatedAt: "0" },
    ],
    added: 330,
    removed: 58,
    workspaces: [{ id: "ws1", hostId: "h1", root: "/srv/shop", git: true, writable: true }],
  },
};

describe("side panel", () => {
  it("reads the panel response", () => {
    const panel = parsePanel(raw);
    expect(panel.run?.id).toBe("r2");
    expect(panel.files.map((file) => file.kind)).toEqual(["M", "A", "M"]);
    expect(panel.workspaces[0].git).toBe(true);
    expect(parsePanel({})).toEqual(EMPTY_PANEL);
    expect(parsePanel(null)).toEqual(EMPTY_PANEL);
  });

  it("groups change ids by workspace for revert-all", () => {
    const groups = changeIdsByWorkspace(parsePanel(raw).files);
    expect(groups.get("ws1")).toEqual(["a", "b", "c"]);
    expect(groups.get("ws2")).toEqual(["d"]);
  });

  it("fetches again after a change tool succeeded", () => {
    const before = panelTick([{ tool: { toolName: "code_read", status: "success" } }]);
    const pending = panelTick([{ tool: { toolName: "code_read", status: "success" } }, { tool: { toolName: "code_edit", status: "pending" } }]);
    const after = panelTick([{ tool: { toolName: "code_read", status: "success" } }, { tool: { toolName: "code_edit", status: "success" } }]);
    expect(pending).toBe(before);
    expect(after).not.toBe(before);
  });

  it("takes the newest checklist from the transcript, else the run", () => {
    const run = parsePanel(raw).run;
    expect(panelChecklist([], run)?.done).toBe(1);
    const items = [
      { tool: { toolName: "todo_update", status: "success", result: { items: [{ title: "Old", status: "pending" }] } } },
      { tool: { toolName: "todo_update", status: "success", result: { items: [{ title: "A", status: "done" }, { title: "B", status: "done" }, { title: "C", status: "pending" }] } } },
    ];
    const list = panelChecklist(items, run);
    expect(list?.total).toBe(3);
    expect(list?.done).toBe(2);
    expect(panelChecklist([], undefined)).toBeUndefined();
  });

  it("opens by itself only when there is work to show", () => {
    expect(panelOpenByDefault(null, EMPTY_PANEL, false)).toBe(false);
    expect(panelOpenByDefault(null, EMPTY_PANEL, true)).toBe(true);
    expect(panelOpenByDefault(null, parsePanel(raw), false)).toBe(true);
    expect(panelOpenByDefault("closed", parsePanel(raw), true)).toBe(false);
    expect(panelOpenByDefault("open", EMPTY_PANEL, false)).toBe(true);
  });

  it("measures a live run to now and a finished one to its end", () => {
    const start = Date.parse("2026-11-21T10:00:00Z");
    expect(runElapsedMs({ startedAt: "2026-11-21T10:00:00Z", updatedAt: "", live: true }, start + 5000)).toBe(5000);
    expect(runElapsedMs({ startedAt: "2026-11-21T10:00:00Z", finishedAt: "2026-11-21T10:01:00Z", updatedAt: "", live: false }, start + 999999)).toBe(60000);
  });
});

describe("panelBrowser", () => {
  const tool = (toolName: string, result: unknown, status = "success") => ({ tool: { toolName, status, result } });
  it("follows the AI browser's last page until it closes", () => {
    expect(panelBrowser([])).toBeUndefined();
    const items = [
      tool("browser_open", { url: "http://localhost:5173/", title: "Shop" }),
      tool("browser_snapshot", { url: "http://localhost:5173/", title: "Shop", text: "…" }),
      tool("browser_click", { url: "http://localhost:5173/cart", title: "Cart", problems: ["error: x", "network: GET /api 500"] }),
      tool("browser_scroll", { y: 400 }),
      tool("browser_type", { url: "http://localhost:5173/x" }, "failed"),
    ];
    expect(panelBrowser(items)).toEqual({ url: "http://localhost:5173/cart", title: "Cart", problems: 2 });
    expect(panelBrowser([...items, tool("browser_close", { closed: true })])).toBeUndefined();
  });
});

describe("terminals", () => {
  it("lists the terminals, newest first", () => {
    const terminals = parseTerminals("ws1", { terminals: [{ id: "t1", name: "dev", shell: "bash", alive: true, created: 1 }, { id: "t2", alive: false, exit: 0, closed: "idle", created: 5 }, { name: "no id" }] });
    expect(terminals.map((item) => item.id)).toEqual(["t2", "t1"]);
    expect(terminals[0]).toMatchObject({ workspaceId: "ws1", alive: false, exit: 0, closed: "idle" });
    expect(parseTerminals("ws1", undefined)).toEqual([]);
  });
  it("reads output and keeps the end of it", () => {
    const read = parseTerminalRead({ terminal: { text: "$ ", next: 40, fresh: true, alive: true, waiting: "shell" } });
    expect(read).toMatchObject({ text: "$ ", next: 40, fresh: true, waiting: "shell" });
    expect(parseTerminalRead({ terminal: { waiting: "other" } }).waiting).toBeUndefined();
    expect(appendTerminal("old", { text: "new", fresh: true })).toBe("new");
    expect(appendTerminal("a\n", { text: "b", fresh: false })).toBe("a\nb");
    // The cut starts at the next line.
    const long = appendTerminal("p".repeat(50) + "\n" + "q".repeat(TERMINAL_KEEP - 10) + "\nend", { text: "!", fresh: false });
    expect(long.startsWith("q") && long.endsWith("\nend!") && long.length === TERMINAL_KEEP - 5).toBe(true);
  });
});

describe("project memory", () => {
  it("reads the files and memories", () => {
    const memory = parseProjectMemory({ files: [{ path: "AGENTS.md", size: 120 }, { size: 3 }], memories: [{ id: "m1", content: "Port 3000", source: "user" }, { id: "m2", content: "Deploy with ws_deploy", source: "x" }, { content: "no id" }], limit: 200 });
    expect(memory.files).toEqual([{ path: "AGENTS.md", size: 120, truncated: false }]);
    expect(memory.memories.map((item) => item.source)).toEqual(["user", "assistant"]);
    expect(parseProjectMemory(undefined)).toEqual({ files: [], memories: [], limit: 200 });
  });
});
