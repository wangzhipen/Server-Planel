import { describe, expect, it } from "vitest";
import { backupTime } from "@/pages/software-host-tools";

describe("config backups", () => {
  it("reads the time from the backup name", () => {
    expect(backupTime("/etc/nginx/nginx.conf.sp-bak-20261108093015")).toBe("2026-11-08 09:30:15");
    expect(backupTime("/etc/other")).toBe("/etc/other");
  });
});
