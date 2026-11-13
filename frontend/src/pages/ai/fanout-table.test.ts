import { describe, expect, it, vi } from "vitest";

vi.mock("@/i18n", () => ({ definePageMessages: () => undefined, useI18n: () => ({ t: (key: string) => key }) }));

import { fanoutRows } from "./fanout-table";

describe("fan-out table", () => {
  it("reads rows from the tool result and its wrapped form", () => {
    const hosts = [{ hostId: "h1", status: "ok", summary: "一切正常", tokens: 10 }, { hostId: "h2", status: "weird", proposedChanges: [{ tool: "host_exec" }] }, { status: "ok" }];
    for (const value of [{ hosts }, { result: { hosts } }]) {
      const rows = fanoutRows(value);
      expect(rows.map((row) => row.hostId)).toEqual(["h1", "h2"]);
      expect(rows[1].status).toBe("failed");
      expect(rows[1].proposedChanges).toHaveLength(1);
    }
    expect(fanoutRows(null)).toEqual([]);
  });
});
