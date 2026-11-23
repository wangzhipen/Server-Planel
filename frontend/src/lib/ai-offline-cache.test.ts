import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { OFFLINE_CONVERSATIONS, OFFLINE_KEY, OFFLINE_MESSAGES, OFFLINE_TEXT, forgetConversation, forgetOffline, offlineMessages, readOffline, rememberConversation, rememberRuns, renameOfflineConversation } from "@/lib/ai-offline-cache";
import { panelTarget } from "@/desktop/shell/agent-offline";

const said = (role: string, content: string, extra: Record<string, unknown> = {}) => ({ role, content, ...extra });

describe("offline Agent cache (CA8)", () => {
  beforeEach(() => {
    const store = new Map<string, string>();
    vi.stubGlobal("window", { localStorage: { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => store.set(key, value), removeItem: (key: string) => store.delete(key) } });
  });
  afterEach(() => vi.unstubAllGlobals());

  it("keeps finished messages only, tools as name and outcome", () => {
    const kept = offlineMessages([
      said("user", "disk full?"),
      said("assistant", "", { pending: true }),
      said("assistant", "broken", { failed: true }),
      said("user", "hidden", { silent: true }),
      said("tool", "", { tool: { toolName: "host_exec", status: "done", resolution: "confirmed", result: { summary: "df -h\nmore" } } }),
      said("assistant", "x".repeat(OFFLINE_TEXT + 50)),
    ]);
    expect(kept.map((item) => item.role)).toEqual(["user", "tool", "assistant"]);
    expect(kept[1].text).toBe("host_exec · confirmed · df -h");
    expect(kept[2].text.length).toBe(OFFLINE_TEXT);
  });

  it("is bounded in conversations and messages", () => {
    for (let index = 0; index < OFFLINE_CONVERSATIONS + 3; index += 1) rememberConversation("alice", `c${index}`, `t${index}`, [said("user", "q")], index);
    const many = Array.from({ length: OFFLINE_MESSAGES + 10 }, (_, index) => said("user", `m${index}`));
    rememberConversation("alice", "big", "big", many);
    const cache = readOffline("alice");
    expect(cache.conversations.length).toBe(OFFLINE_CONVERSATIONS);
    expect(cache.conversations[0].id).toBe("big");
    expect(cache.conversations[0].messages.length).toBe(OFFLINE_MESSAGES);
    expect(cache.conversations[0].messages.at(-1)?.text).toBe(`m${OFFLINE_MESSAGES + 9}`);
  });

  it("never shows another user's copy, and signing out clears it", () => {
    rememberConversation("alice", "c1", "secret", [said("user", "q")]);
    rememberRuns("alice", [{ id: "r1", title: "restart nginx", status: "done", at: "now" }]);
    expect(readOffline("bob").conversations).toEqual([]);
    expect(readOffline("bob").runs).toEqual([]);
    expect(readOffline("alice").runs[0].title).toBe("restart nginx");
    forgetOffline();
    expect(window.localStorage.getItem(OFFLINE_KEY)).toBeNull();
    expect(readOffline("alice").conversations).toEqual([]);
  });

  it("survives damaged storage and ignores empty users", () => {
    window.localStorage.setItem(OFFLINE_KEY, "{not json");
    expect(readOffline("alice").conversations).toEqual([]);
    rememberConversation("", "c1", "t", [said("user", "q")]);
    rememberRuns("", [{ id: "r1", title: "x", status: "done", at: "now" }]);
    expect(window.localStorage.getItem(OFFLINE_KEY)).toBe("{not json");
  });

  it("checks the panel's host and port only", () => {
    expect(panelTarget("https://113.44.208.126:8443")).toEqual({ target: "113.44.208.126", ports: [8443] });
    expect(panelTarget("https://panel.example.com")).toEqual({ target: "panel.example.com", ports: [443] });
    expect(panelTarget("http://10.0.0.2/app/x")).toEqual({ target: "10.0.0.2", ports: [80] });
    expect(panelTarget("not a url")).toBeNull();
  });
});

// Acceptance 2026-11-23 (bug 28): deleting or renaming a conversation
// changes the offline copy too.
describe("offline copy follows delete and rename", () => {
  beforeEach(() => {
    const store = new Map<string, string>();
    vi.stubGlobal("window", { localStorage: { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => store.set(key, value), removeItem: (key: string) => store.delete(key) } });
  });
  afterEach(() => vi.unstubAllGlobals());
  it("forgets a deleted conversation and keeps a new title", () => {
    forgetOffline();
    rememberConversation("u", "c1", "旧标题", [{ role: "user", content: "你好" }]);
    rememberConversation("u", "c2", "第二个", [{ role: "user", content: "在吗" }]);
    renameOfflineConversation("c2", "新标题");
    forgetConversation("c1");
    const cache = readOffline("u");
    expect(cache.conversations.map((item) => [item.id, item.title])).toEqual([["c2", "新标题"]]);
  });
});
