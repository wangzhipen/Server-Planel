import { describe, expect, it } from "vitest";
import { clockSkew, parseServers } from "./host-clock";

describe("host clock", () => {
  it("reports skew only beyond two seconds", () => {
    expect(clockSkew(1000, 1000_000)).toBe(0);
    expect(clockSkew(1002, 1000_000)).toBe(0);
    expect(clockSkew(1010, 1000_000)).toBe(10);
    expect(clockSkew(990, 1000_000)).toBe(-10);
    expect(clockSkew(0, 1000_000)).toBe(0);
  });
  it("splits servers on lines, spaces and commas", () => {
    expect(parseServers("ntp.aliyun.com\n 192.168.1.1, time.cloudflare.com，a\n\n")).toEqual(["ntp.aliyun.com", "192.168.1.1", "time.cloudflare.com", "a"]);
    expect(parseServers("  ")).toEqual([]);
  });
});
