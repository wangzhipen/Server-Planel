import { describe, expect, it } from "vitest";
import { normalizeOverview } from "@/pages/storage/types";

describe("storage overview from the server", () => {
  it("turns null lists into empty ones", () => {
    const overview = normalizeOverview({ devices: null, filesystems: [{ mountpoint: "/" }], fstab: null, swap: { entries: null, total: 0, memTotal: 1024 }, tools: null });
    expect(overview.devices).toEqual([]);
    expect(overview.fstab).toEqual([]);
    expect(overview.swap.entries).toEqual([]);
    expect(overview.swap.memTotal).toBe(1024);
    expect(overview.filesystems).toHaveLength(1);
    expect(overview.tools).toEqual({});
  });

  it("survives a missing overview", () => {
    expect(normalizeOverview(undefined).swap.entries).toEqual([]);
  });
});
