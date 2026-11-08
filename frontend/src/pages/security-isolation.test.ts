import { describe, expect, it } from "vitest";
import { parseKeep } from "./security-isolation";

describe("parseKeep", () => {
  it("splits on spaces, commas and lines and drops duplicates", () => {
    expect(parseKeep("203.0.113.10, 203.0.113.10\n198.51.100.1，10.0.0.2")).toEqual({ keep: ["203.0.113.10", "198.51.100.1", "10.0.0.2"], invalid: [] });
  });
  it("rejects loopback, out-of-range, IPv6 and names", () => {
    expect(parseKeep("127.0.0.1 256.1.1.1 ::1 example.com").invalid).toEqual(["127.0.0.1", "256.1.1.1", "::1", "example.com"]);
    expect(parseKeep("  ")).toEqual({ keep: [], invalid: [] });
  });
});
