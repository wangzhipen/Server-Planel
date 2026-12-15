import { describe, expect, it } from "vitest";
import { auditLink } from "@/pages/error-hotspots";
import { gitMissing, parseGitStatus } from "@/lib/ide-git";

describe("error hotspots", () => {
  it("links to the audit log filtered to the failure, background included", () => {
    const link = new URL(auditLink({ action: "host_operation.exec.powershell" }, 7), "https://panel.test");
    expect(link.pathname).toBe("/audit");
    expect(Object.fromEntries(link.searchParams)).toEqual({ q: "host_operation.exec.powershell", outcome: "failed", system: "1", range: "7d" });
    expect(new URL(auditLink({ action: "x" }, 1), "https://p.test").searchParams.get("range")).toBe("24h");
    expect(new URL(auditLink({ action: "x" }, 30), "https://p.test").searchParams.get("range")).toBe("30d");
  });
});

describe("no Git for Windows", () => {
  it("reads the server's no-Git answer and recognises the client's error", () => {
    expect(parseGitStatus({ git: false, repo: false, windowsGit: true })).toMatchObject({ git: false, windowsGit: true });
    expect(parseGitStatus({ git: true, repo: true }).windowsGit).toBeUndefined();
    expect(gitMissing(new Error("这一步要用 Git for Windows … git-scm.com"))).toBe(true);
    expect(gitMissing(new Error("workspace root is missing"))).toBe(false);
  });
});
