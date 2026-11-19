import { describe, expect, it } from "vitest";
import { defaultName, localInput } from "@/pages/database/pitr";

describe("point-in-time recovery helpers", () => {
  it("names the new database like the server does", () => {
    expect(defaultName("shop", new Date("2026-11-19T08:05:09Z"))).toBe("shop_at_1119_0805");
    expect(defaultName("my-db", new Date("2026-01-02T03:04:05Z"))).toBe("my_db_at_0102_0304");
    const long = defaultName("x".repeat(80), new Date("2026-11-19T08:05:09Z"));
    expect(long).toHaveLength(63);
    expect(long.endsWith("_at_1119_0805")).toBe(true);
  });
  it("formats a local time to the second", () => {
    expect(localInput(new Date(2026, 10, 19, 7, 3, 9))).toBe("2026-11-19T07:03:09");
  });
});
