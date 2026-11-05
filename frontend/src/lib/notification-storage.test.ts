import { afterEach, describe, expect, it, vi } from "vitest";
import { notificationStorageKey, readDismissed, writeDismissed } from "./notification-storage";

afterEach(() => vi.unstubAllGlobals());
describe("notification identity", () => {
  it("keeps local hiding separate for users and panel origins", () => {
    const entries = new Map<string, string>();
    vi.stubGlobal("window", { location: { origin: "https://panel.example" }, localStorage: { getItem: (key: string) => entries.get(key) ?? null, setItem: (key: string, value: string) => entries.set(key, value) } });
    entries.set("server-panel-dismissed-notifications", JSON.stringify(["shared-event"]));
    expect([...readDismissed("b")]).toEqual([]); // Unsafe legacy key is not migrated across users.
    writeDismissed("a", new Set(["shared-event"]));
    expect(readDismissed("a").has("shared-event")).toBe(true);
    expect(readDismissed("b").has("shared-event")).toBe(false);
    expect(notificationStorageKey("a", "dismissed", "https://other.example")).not.toBe(notificationStorageKey("a"));
    expect([...readDismissed("")]).toEqual([]);
  });
});
