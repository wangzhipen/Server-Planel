import { describe, expect, it } from "vitest";
import { applySnapshot, collectSnapshot, loadSyncState, parseSnapshot, saveSyncState, snapshotHash } from "./client-sync";

function memoryStorage(initial: Record<string, string> = {}) {
  const data = new Map(Object.entries(initial));
  return {
    data,
    get length() {
      return data.size;
    },
    key: (index: number) => [...data.keys()][index] ?? null,
    getItem: (key: string) => data.get(key) ?? null,
    setItem: (key: string, value: string) => {
      data.set(key, value);
    },
  };
}

describe("client settings sync", () => {
  it("collects workspaces, snippets and appearance but not photos or other keys", () => {
    const storage = memoryStorage({
      "server-panel-desktop-workspaces:p1": "[]",
      "server-panel-terminal-snippets-v1": JSON.stringify([{ name: "df" }]),
      "server-panel-preferences": JSON.stringify({ accent: "teal", photo: "data:image/png;base64,AAAA", idleLogoutMinutes: 5 }),
      "server-panel-session-token": "secret",
    });
    const snapshot = collectSnapshot(storage, { hotkeyShow: "Ctrl+Alt+P" });
    expect(Object.keys(snapshot.storage).sort()).toEqual(["server-panel-desktop-workspaces:p1", "server-panel-preferences", "server-panel-terminal-snippets-v1"]);
    expect(JSON.parse(snapshot.storage["server-panel-preferences"])).toEqual({ accent: "teal" });
    expect(snapshot.shortcuts).toEqual({ hotkeyShow: "Ctrl+Alt+P" });
  });

  it("changes the hash only when something synced changes", () => {
    const a = collectSnapshot(memoryStorage({ "server-panel-theme": "dark" }), {});
    const b = collectSnapshot(memoryStorage({ "server-panel-theme": "dark", other: "x" }), {});
    const c = collectSnapshot(memoryStorage({ "server-panel-theme": "light" }), {});
    expect(snapshotHash(a)).toBe(snapshotHash(b));
    expect(snapshotHash(a)).not.toBe(snapshotHash(c));
  });

  it("drops keys and shortcuts a copy should not carry", () => {
    const parsed = parseSnapshot({ storage: { "server-panel-theme": "dark", "server-panel-session-token": "x", "server-panel-desktop-workspaces:p": 5 }, shortcuts: { hotkeyShow: "Ctrl+Alt+P", hotkeyDrop: "rm -rf /", other: "Ctrl+X" } });
    expect(parsed).toEqual({ storage: { "server-panel-theme": "dark" }, shortcuts: { hotkeyShow: "Ctrl+Alt+P" } });
    expect(parseSnapshot(null)).toBeNull();
    expect(parseSnapshot({ storage: "nope" })).toBeNull();
  });

  it("merges appearance into the local preferences and survives a broken copy", () => {
    const storage = memoryStorage({ "server-panel-preferences": JSON.stringify({ accent: "sage", photo: "mine", idleLogoutMinutes: 5 }) });
    applySnapshot(storage, { storage: { "server-panel-preferences": JSON.stringify({ accent: "rose", photo: "theirs" }), "server-panel-theme": "dark" }, shortcuts: {} });
    expect(JSON.parse(storage.getItem("server-panel-preferences")!)).toEqual({ accent: "rose", photo: "mine", idleLogoutMinutes: 5 });
    expect(storage.getItem("server-panel-theme")).toBe("dark");
    applySnapshot(storage, { storage: { "server-panel-preferences": "{broken" }, shortcuts: {} });
    expect(JSON.parse(storage.getItem("server-panel-preferences")!).accent).toBe("rose");
  });

  it("keeps its own state and starts off when there is none", () => {
    const storage = memoryStorage();
    expect(loadSyncState(storage)).toEqual({ enabled: false, version: 0, hash: "", at: 0 });
    saveSyncState(storage, { enabled: true, version: 3, hash: "h", at: 1 });
    expect(loadSyncState(storage)).toEqual({ enabled: true, version: 3, hash: "h", at: 1 });
    storage.setItem("server-panel-client-sync", "{bad");
    expect(loadSyncState(storage).enabled).toBe(false);
  });
});
