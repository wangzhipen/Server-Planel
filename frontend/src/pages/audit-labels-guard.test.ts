import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import { auditTitle } from "./audit-describe";

// Every audit action the panel has recorded reads as words in the audit log
// and the overview's recent activity, never as a raw code like storage.ntp.sync.
// audit-actions-seen.txt lists the distinct actions in a production audit log
// (2026-11-14); add new actions there when the server starts recording them.
const seen = readFileSync(join(__dirname, "audit-actions-seen.txt"), "utf8").split(/\r?\n/).map((line) => line.trim()).filter(Boolean);

describe("audit action labels", () => {
  it("labels every action the panel records", () => {
    const unlabelled = seen.filter((action) => auditTitle({ id: "", userId: "", username: "", role: "", action, outcome: "success", createdAt: "" }) === action);
    if (unlabelled.length) console.log("UNLABELLED " + unlabelled.join(" "));
    expect(unlabelled).toEqual([]);
  });
});
