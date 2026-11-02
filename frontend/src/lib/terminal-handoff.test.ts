import { beforeEach, describe, expect, it, vi } from "vitest";
import { TERMINAL_HANDOFF_EVENT, announceHandoff, handoffKey, saveLiveSessions, storeHandoff, takeHandoff, takeLiveSessions, type HandoffRequest } from "./terminal-handoff";

const sessions = [{ relay: "relay-one", title: "1" }];

function memoryStorage() {
  const items = new Map<string, string>();
  return {
    getItem: (key: string) => items.get(key) ?? null,
    setItem: (key: string, value: string) => { items.set(key, value); },
    removeItem: (key: string) => { items.delete(key); },
  };
}

describe("terminal handoff", () => {
  beforeEach(() => {
    vi.stubGlobal("window", Object.assign(new EventTarget(), { localStorage: memoryStorage(), sessionStorage: memoryStorage() }));
  });

  it("gives the shells to the window they were meant for, once", () => {
    storeHandoff("h1", "d1", sessions);
    expect(takeHandoff("h1", "main")).toEqual([]);
    expect(takeHandoff("h1", "d1")).toEqual(sessions);
    expect(takeHandoff("h1", "d1")).toEqual([]);
  });

  it("ignores a handoff the gateway has already given up on", () => {
    storeHandoff("h1", "d1", sessions);
    expect(takeHandoff("h1", "d1", Date.now() + 60_000)).toEqual([]);
    expect(window.localStorage.getItem(handoffKey("h1"))).toBeNull();
  });

  it("clears a stale handoff left for a window that never came", () => {
    storeHandoff("h1", "d1", sessions);
    expect(takeHandoff("h1", "main", Date.now() + 60_000)).toEqual([]);
    expect(window.localStorage.getItem(handoffKey("h1"))).toBeNull();
  });

  it("survives a damaged entry", () => {
    window.localStorage.setItem(handoffKey("h1"), "{not json");
    expect(takeHandoff("h1", "d1")).toEqual([]);
  });

  it("lets the terminal page answer with the path to open", () => {
    const answer = (event: Event) => { (event as CustomEvent<HandoffRequest>).detail.moved = "/hosts/h1/terminal"; };
    expect(announceHandoff("/terminal", "d1")).toBe("/terminal");
    window.addEventListener(TERMINAL_HANDOFF_EVENT, answer);
    expect(announceHandoff("/terminal", "d1")).toBe("/hosts/h1/terminal");
    window.removeEventListener(TERMINAL_HANDOFF_EVENT, answer);
  });

  it("restores this window's shells after a reload, once", () => {
    saveLiveSessions("/terminal", "h1", sessions);
    expect(takeLiveSessions("/terminal", "h1")).toEqual(sessions);
    expect(takeLiveSessions("/terminal", "h1")).toEqual([]);
  });

  it("never gives one page's shells to another terminal tab on the same host", () => {
    saveLiveSessions("/hosts/h1/terminal", "h1", sessions);
    expect(takeLiveSessions("/terminal", "h1")).toEqual([]);
    expect(takeLiveSessions("/hosts/h1/terminal", "h1")).toEqual(sessions);
  });
});
