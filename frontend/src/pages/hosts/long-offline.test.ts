import { describe, expect, it } from "vitest";
import { longOfflineHosts } from "./long-offline";

const now = Date.parse("2026-12-05T12:00:00Z");
const hosts = [{ id: "a", name: "web" }, { id: "b", name: "db" }, { id: "c", name: "old", enabled: false }, { id: "d", name: "new" }];

describe("longOfflineHosts", () => {
  it("lists enabled hosts offline for a day or more, longest first", () => {
    const items = [
      { hostId: "a", status: "offline", lastSampleAt: "2026-12-04T10:00:00Z" },
      { hostId: "b", status: "offline", lastSampleAt: "2026-12-01T12:00:00Z" },
      { hostId: "c", status: "offline", lastSampleAt: "2026-11-01T12:00:00Z" },
      { hostId: "d", status: "offline" },
    ];
    expect(longOfflineHosts(items, hosts, now)).toEqual([{ id: "b", name: "db", days: 4 }, { id: "a", name: "web", days: 1 }]);
  });
  it("skips hosts online or offline for under a day", () => {
    const items = [{ hostId: "a", status: "online", lastSampleAt: "2026-12-01T00:00:00Z" }, { hostId: "b", status: "offline", lastSampleAt: "2026-12-05T01:00:00Z" }];
    expect(longOfflineHosts(items, hosts, now)).toEqual([]);
  });
});
