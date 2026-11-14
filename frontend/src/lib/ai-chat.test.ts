import { describe, expect, it } from "vitest";
import { dateBucket, effectiveMode, formatElapsed, greetingPart, groupByDate, traitsFor, waitLevel, modelWaitState } from "./ai-chat";

describe("ai chat helpers", () => {
  it("reads model traits and falls back to every mode", () => {
    const traits = { "deepseek-reasoner": { thinking: "always", modes: ["standard", "deep"] } };
    expect(traitsFor("deepseek-reasoner", traits)).toEqual({ thinking: "always", modes: ["standard", "deep"] });
    expect(traitsFor("unknown", traits)).toEqual({ thinking: "none", modes: ["fast", "standard", "deep"] });
    expect(effectiveMode("fast", traitsFor("deepseek-reasoner", traits))).toBe("standard");
    expect(effectiveMode("deep", traitsFor("deepseek-reasoner", traits))).toBe("deep");
  });

  it("formats elapsed time and grades slow first tokens", () => {
    expect(formatElapsed(820)).toBe("0.8s");
    expect(formatElapsed(12_400)).toBe("12s");
    expect(formatElapsed(65_000)).toBe("1m 05s");
    expect(waitLevel(3_000)).toBe("normal");
    expect(waitLevel(9_000)).toBe("slow");
    expect(waitLevel(30_000)).toBe("stalled");
  });

  it("groups conversations by date", () => {
    const now = new Date(2026, 9, 13, 15, 0, 0);
    expect(dateBucket(new Date(2026, 9, 13, 9).toISOString(), now)).toBe("today");
    expect(dateBucket(new Date(2026, 9, 12, 23).toISOString(), now)).toBe("yesterday");
    expect(dateBucket(new Date(2026, 9, 9).toISOString(), now)).toBe("week");
    expect(dateBucket(new Date(2026, 8, 20).toISOString(), now)).toBe("month");
    expect(dateBucket("bogus", now)).toBe("older");
    const groups = groupByDate([{ updatedAt: new Date(2026, 9, 13, 9).toISOString() }, { updatedAt: new Date(2025, 0, 1).toISOString() }, { updatedAt: new Date(2026, 9, 13, 8).toISOString() }], now);
    expect(groups.map((group) => [group.bucket, group.rows.length])).toEqual([["today", 2], ["older", 1]]);
    expect(greetingPart(now)).toBe("afternoon");
  });

  it("greets by the same hours everywhere, with late night before five", () => {
    const at = (hour: number, minute = 0) => greetingPart(new Date(2026, 10, 15, hour, minute));
    expect([at(0), at(4, 59), at(5), at(5, 33), at(10, 59), at(11), at(13), at(18), at(23)]).toEqual(["night", "night", "morning", "morning", "morning", "noon", "afternoon", "evening", "evening"]);
  });
});


describe("model round waiting", () => {
  it("does not blame the model while tools are running", () => {
    expect(modelWaitState("tool_running", 100_000, 500, 0).level).toBe("normal");
  });
  it("starts the slow indicator again for each new model round", () => {
    expect(modelWaitState("provider_connect", 100_000, 99_000, 0).level).toBe("normal");
    expect(modelWaitState("provider_connect", 110_000, 99_000, 0).level).toBe("slow");
    expect(modelWaitState("provider_connect", 130_000, 99_000, 0).level).toBe("stalled");
  });
});
