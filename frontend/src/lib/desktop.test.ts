import { describe, expect, it } from "vitest";
import { DESKTOP_TAB_LIMIT, isStickyPath, openDesktopTab } from "./desktop";

describe("openDesktopTab", () => {
  it("switches to a page that is already open", () => {
    expect(openDesktopTab(["/app/", "/app/hosts"], "/app/", "/app/hosts", false)).toEqual(["/app/", "/app/hosts"]);
  });

  it("takes over the current tab in place", () => {
    expect(openDesktopTab(["/app/a", "/app/b"], "/app/a", "/app/c", false)).toEqual(["/app/c", "/app/b"]);
  });

  it("keeps a terminal and opens beside it", () => {
    expect(openDesktopTab(["/app/hosts/h1/terminal", "/app/b"], "/app/hosts/h1/terminal", "/app/c", false)).toEqual(["/app/hosts/h1/terminal", "/app/c", "/app/b"]);
  });

  it("opens a new tab when asked", () => {
    expect(openDesktopTab(["/app/a"], "/app/a", "/app/b", true)).toEqual(["/app/a", "/app/b"]);
  });

  it("makes room by dropping a plain page, never live work", () => {
    const full = Array.from({ length: DESKTOP_TAB_LIMIT }, (_, index) => `/app/terminal-${index}/terminal`);
    full[3] = "/app/plain";
    const next = openDesktopTab(full, full[0], "/app/new", true);
    expect(next).toHaveLength(DESKTOP_TAB_LIMIT);
    expect(next).not.toContain("/app/plain");
    expect(next).toContain("/app/new");
  });
});

describe("isStickyPath", () => {
  it("looks at the page, not the query", () => {
    expect(isStickyPath("/app/hosts/h1/files?path=/etc")).toBe(true);
    expect(isStickyPath("/app/monitor")).toBe(false);
  });
});
