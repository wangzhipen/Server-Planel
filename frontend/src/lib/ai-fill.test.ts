import { describe, expect, it } from "vitest";
import { parseThresholdLine } from "@/lib/ai-fill";
import { aiEntryBlock, parseHostAIAccess } from "@/lib/ai-access";

const metrics = ["cpu_percent", "disk_percent", "load_1"];

describe("AI fill for alert thresholds", () => {
  it("reads the first rule line for a known metric", () => {
    expect(parseThresholdLine("cpu_percent > 90% for 5m", metrics)).toEqual({ metric: "cpu_percent", operator: ">", threshold: 90, durationSeconds: 300 });
    expect(parseThresholdLine("\n disk_percent >= 85 for 30 seconds\nload_1 > 4", metrics)).toEqual({ metric: "disk_percent", operator: ">=", threshold: 85, durationSeconds: 30 });
    expect(parseThresholdLine("load_1 > 2.5", metrics)).toEqual({ metric: "load_1", operator: ">", threshold: 2.5, durationSeconds: 300 });
    expect(parseThresholdLine("load_1 > 2 for 1h", metrics)?.durationSeconds).toBe(3600);
  });

  it("refuses anything that does not fit the form", () => {
    for (const text of ["", "memory_bogus > 1", "cpu_percent => 90", "cpu_percent > ninety", "cpu_percent > 90 for 2d", "cpu_percent > 90 for 25h", "rm -rf /", "cpu_percent > 90; drop"]) {
      expect(parseThresholdLine(text, metrics), text).toBeUndefined();
    }
  });
});

describe("AI entry availability", () => {
  it("blocks by host access and what the entry needs", () => {
    expect(aiEntryBlock(undefined, "change")).toBeUndefined();
    expect(aiEntryBlock({ access: "full", canChange: true }, "change")).toBeUndefined();
    expect(aiEntryBlock({ access: "denied", canChange: false }, "read")).toBe("aiAccess.denied");
    expect(aiEntryBlock({ access: "off", canChange: false }, "read")).toBe("aiAccess.off");
    expect(aiEntryBlock({ access: "readonly", canChange: false }, "read")).toBeUndefined();
    expect(aiEntryBlock({ access: "readonly", canChange: false }, "change")).toBe("aiAccess.readonly");
    expect(aiEntryBlock({ access: "full", canChange: false }, "change")).toBe("aiAccess.view");
  });

  it("reads only known access levels", () => {
    expect(parseHostAIAccess({ access: "off", canChange: true })).toEqual({ access: "off", canChange: true });
    expect(parseHostAIAccess({ access: "admin" })).toBeUndefined();
    expect(parseHostAIAccess(null)).toBeUndefined();
  });
});

describe("AI fill for firewall rules", () => {
  it("reads allow and deny lines", async () => {
    const { parseFirewallLines } = await import("@/lib/ai-fill");
    expect(parseFirewallLines("allow 3306/tcp from 10.0.0.0/8\n# web\nallow 80\ndeny 6379")).toEqual([
      { port: "3306", proto: "tcp", source: "10.0.0.0/8", action: "allow" },
      { port: "80", proto: "tcp", source: "", action: "allow" },
      { port: "6379", proto: "tcp", source: "", action: "close" },
    ]);
    expect(parseFirewallLines("allow 8000-8100/udp")).toEqual([{ port: "8000-8100", proto: "udp", source: "", action: "allow" }]);
  });

  it("never closes SSH or the panel and refuses anything odd", async () => {
    const { parseFirewallLines } = await import("@/lib/ai-fill");
    for (const text of ["deny 22", "deny 20-30", "close 8443/tcp", "allow 80\ndeny 8080", "allow 70000", "allow 90-80", "allow 80 from evil.example", "iptables -F", ""]) {
      expect(parseFirewallLines(text), text).toBeUndefined();
    }
  });
});
