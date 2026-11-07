import { describe, expect, it } from "vitest";
import { DESKTOP_TAB_LIMIT, desktopLoginTarget, isStickyPath, openDesktopTab } from "./desktop";

describe("openDesktopTab", () => {
  it("refuses a thirteenth live tab without evicting work", () => {
    const full = Array.from({ length: DESKTOP_TAB_LIMIT }, (_, i) => `/app/hosts/${i}/terminal`);
    expect(openDesktopTab(full, full[0], "/app/new", true)).toEqual(full);
    expect(openDesktopTab(full, full[0], full[2], true)).toEqual(full);
  });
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

describe("desktopLoginTarget", () => {
  it("keeps mini role even when sign-out lost the query", () => {
    expect(desktopLoginTarget("m123", "")).toBe("/app/__mini");
    expect(desktopLoginTarget("m123", "?next=/app/hosts")).toBe("/app/__mini");
    expect(desktopLoginTarget("main", "?next=/app/hosts/h/terminal")).toBe("/app/hosts/h/terminal");
  });
  it("rejects external and malformed return paths", () => {
    for (const next of ["//evil.test", "https://evil.test", "/app/\\evil", "/app/\nfoo", "/login"]) {
      expect(desktopLoginTarget("main", `?next=${encodeURIComponent(next)}`)).toBe("/app/");
    }
  });
});

describe("isStickyPath", () => {
  it("looks at the page, not the query", () => {
    expect(isStickyPath("/app/hosts/h1/files?path=/etc")).toBe(true);
    expect(isStickyPath("/app/monitor")).toBe(false);
  });
  it("treats settings sections as forms, even when named like a live page", () => {
    expect(isStickyPath("/app/settings/terminal")).toBe(false);
    expect(isStickyPath("/app/settings/ai")).toBe(false);
    expect(isStickyPath("/app/hosts/h1/terminal")).toBe(true);
  });
  it("lets settings sections replace each other in one tab", () => {
    expect(openDesktopTab(["/app/settings/terminal"], "/app/settings/terminal", "/app/settings/appearance", false)).toEqual(["/app/settings/appearance"]);
  });
});
