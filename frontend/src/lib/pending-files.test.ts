import { describe, expect, it, vi } from "vitest";
import { findPaths, parentPath, peekFiles, queueFiles, takeFiles } from "./pending-files";

describe("pending files", () => {
  it("finds absolute paths in output", () => {
    expect(findPaths("error in /etc/nginx/nginx.conf:12 near")).toEqual([{ start: 9, path: "/etc/nginx/nginx.conf" }]);
    expect(findPaths("ls '/var/log/' and (/opt/app).")).toEqual([{ start: 4, path: "/var/log/" }, { start: 20, path: "/opt/app" }]);
    expect(findPaths("see https://example.com/a/b")).toEqual([]);
    expect(findPaths("a / b")).toEqual([]);
    expect(findPaths("x/y/z")).toEqual([]);
    expect(findPaths(`error in C:\\ProgramData\\ssh\\sshd_config:18 near`)).toEqual([{ start: 9, path: `C:\\ProgramData\\ssh\\sshd_config` }]);
  });
  it("finds a path's folder", () => {
    expect(parentPath("/etc/hosts")).toBe("/etc");
    expect(parentPath("/etc/")).toBe("/");
    expect(parentPath("/etc/nginx/")).toBe("/etc");
  });
  it("hands work to one host once", () => {
    vi.stubGlobal("window", { dispatchEvent: vi.fn() });
    queueFiles({ hostId: "h1", path: "/root" });
    expect(peekFiles("h2")).toBeNull();
    expect(takeFiles("h1")?.path).toBe("/root");
    expect(takeFiles("h1")).toBeNull();
  });
});
