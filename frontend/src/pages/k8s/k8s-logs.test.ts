import { describe, expect, it } from "vitest";
import { mergePodLogs, splitTimestamp } from "./k8s-logs";

describe("merged pod logs", () => {
  it("splits the timestamp kubectl adds", () => {
    expect(splitTimestamp("2026-11-09T01:02:03.123456789Z GET /health 200")).toEqual({ at: Date.parse("2026-11-09T01:02:03.123456789Z"), time: "2026-11-09T01:02:03.123456789Z", text: "GET /health 200" });
    expect(splitTimestamp("plain line").text).toBe("plain line");
    expect(Number.isNaN(splitTimestamp("plain line").at)).toBe(true);
  });

  it("merges pods by time, keeping untimed lines after their predecessor", () => {
    const merged = mergePodLogs([
      ["web-a", ["2026-11-09T01:00:01.5Z first a", "  continued", "2026-11-09T01:00:03Z second a"]],
      ["web-b", ["2026-11-09T01:00:02.25Z first b", "2026-11-09T01:00:03Z second b"]],
    ]);
    expect(merged.map((line) => `${line.pod}:${line.text}`)).toEqual([
      "web-a:first a", "web-a:  continued", "web-b:first b", "web-a:second a", "web-b:second b",
    ]);
  });

  it("keeps a pod without timestamps in order", () => {
    expect(mergePodLogs([["p", ["one", "two"]]]).map((line) => line.text)).toEqual(["one", "two"]);
  });
});
