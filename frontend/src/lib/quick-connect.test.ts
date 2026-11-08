import { beforeEach, describe, expect, it, vi } from "vitest";
import { hostTarget, readFavouriteHosts, toggleFavouriteHost } from "./quick-connect";

describe("quick connect", () => {
  beforeEach(() => {
    const items = new Map<string, string>();
    vi.stubGlobal("localStorage", { getItem: (key: string) => items.get(key) ?? null, setItem: (key: string, value: string) => { items.set(key, value); } });
  });
  it("opens a server where asked", () => {
    expect(hostTarget("h 1", "terminal")).toBe("/hosts/h%201/terminal");
    expect(hostTarget("h1", "desktop")).toBe("/hosts/h1/remote-desktop");
  });
  it("stars and unstars servers", () => {
    expect(toggleFavouriteHost("a")).toEqual(["a"]);
    expect(toggleFavouriteHost("b")).toEqual(["a", "b"]);
    expect(toggleFavouriteHost("a")).toEqual(["b"]);
    expect(readFavouriteHosts()).toEqual(["b"]);
  });
  it("survives a damaged entry", () => {
    localStorage.setItem("server-panel:favourite-hosts", "{oops");
    expect(readFavouriteHosts()).toEqual([]);
  });
});
