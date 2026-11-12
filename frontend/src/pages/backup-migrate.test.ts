import { describe, expect, it } from "vitest";
import { defaultSelection, type MoveItem } from "./backup-migrate";

const item = (artifactId: string, extra: Partial<MoveItem>): MoveItem => ({ step: 4, kind: "files", artifactId, name: artifactId, size: 1, createdAt: "2026-11-12T00:00:00Z", verified: true, action: "restore", problems: [], ready: true, ...extra });

describe("host move", () => {
  it("picks ready items and leaves manual and blocked ones out", () => {
    const chosen = defaultSelection([
      item("site", {}),
      item("etc", { kind: "config", action: "stage" }),
      item("app", { kind: "application", action: "manual", ready: false, problems: ["reinstall_app"] }),
      item("db", { kind: "database", ready: false, problems: ["no_connection"] }),
      item("old", { verified: false, problems: ["unverified"] }),
    ]);
    expect([...chosen].sort()).toEqual(["etc", "old", "site"]);
  });
});
