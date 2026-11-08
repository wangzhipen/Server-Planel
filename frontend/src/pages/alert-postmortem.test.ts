import { describe, expect, it } from "vitest";
import type { V8AlertCenterEvent } from "@/api/generated/v8";
import { buildPostmortem, spanText } from "./alert-postmortem";

const en = (_zh: string, english: string, values?: Record<string, string | number>) => english.replace(/\{(\w+)\}/g, (_, key) => String(values?.[key] ?? ""));

describe("postmortem", () => {
  it("writes response times in words", () => {
    expect(spanText(0, en)).toBe("");
    expect(spanText(42, en)).toBe("42 s");
    expect(spanText(125, en)).toBe("2 min");
    expect(spanText(3900, en)).toBe("1 h 5 min");
    expect(spanText(90000, en)).toBe("1 d 1 h");
  });
  it("puts the panel's facts first and leaves empty sections to be written", () => {
    const event = { id: "e1", source: "monitor", key: "cpu", level: "critical", title: "CPU high", text: "", state: "resolved", count: 3, firstAt: "2026-11-08T10:00:00Z", lastAt: "2026-11-08T10:30:00Z", ackAt: "2026-11-08T10:02:00Z", ackBy: "admin", resolvedAt: "2026-11-08T10:30:00Z" } as V8AlertCenterEvent;
    const text = buildPostmortem(event, "web01", [{ at: "2026-11-08T09:55:00Z", label: "Change", title: "deploy" }], { impact: "", cause: "a runaway job", fix: "", actions: "" }, en, (value) => value);
    expect(text).toContain("# Postmortem：CPU high");
    expect(text).toContain("- **Host**：web01");
    expect(text).toContain("2026-11-08T10:02:00Z · admin（2 min）");
    expect(text).toContain("after 30 min");
    expect(text).toContain("- 2026-11-08T09:55:00Z [Change] deploy");
    expect(text).toContain("## Root cause\n\na runaway job");
    expect(text).toContain("## Impact\n\n(to be written)");
  });
});
