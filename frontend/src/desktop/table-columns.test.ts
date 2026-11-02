import { describe, expect, it } from "vitest";
import { columnKey, withWidths } from "@/desktop/table-columns";

describe("column widths", () => {
  it("names a table the same on every host, without the query", () => {
    const labels = ["名称", "状态"];
    expect(columnKey("/app/hosts/host-1/services?tab=a", labels)).toBe(columnKey("/app/hosts/host-2/services", labels));
    expect(columnKey("/app/hosts/host-1/services", labels)).not.toBe(columnKey("/app/hosts/host-1/ports", labels));
    expect(columnKey("/app/audit", labels)).not.toBe(columnKey("/app/audit", ["名称"]));
  });

  it("drops a table's widths on reset", () => {
    expect(withWidths({ a: [1, 2], b: [3] }, "a", null)).toEqual({ b: [3] });
  });

  it("forgets the longest-untouched tables first", () => {
    let saved: Record<string, number[]> = {};
    for (let index = 0; index < 201; index += 1) saved = withWidths(saved, `table-${index}`, [index]);
    expect(Object.keys(saved)).toHaveLength(200);
    expect(saved["table-0"]).toBeUndefined();
    saved = withWidths(saved, "table-1", [9]);
    saved = withWidths(saved, "new", [1]);
    expect(saved["table-1"]).toEqual([9]);
    expect(saved["table-2"]).toBeUndefined();
  });
});
