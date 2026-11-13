import { describe, expect, it, vi } from "vitest";

vi.mock("@/i18n", () => ({ definePageMessages: () => undefined, localize: (_zh: string, en: string) => en, useI18n: () => ({ t: (key: string) => key }) }));

import { findingTarget, findingText } from "./report-findings";

describe("report findings", () => {
  it("only go to places inside the panel", () => {
    expect(findingTarget({ title: "disk", severity: "critical", link: "/hosts/h1/storage" })).toBe("panel:/hosts/h1/storage");
    expect(findingTarget({ title: "x", severity: "info", link: "https://evil.example", hostId: "h2" })).toBe("panel:/hosts/h2");
    expect(findingTarget({ title: "x", severity: "info", link: "//evil.example" })).toBeUndefined();
    expect(findingTarget({ title: "x", severity: "info", hostId: "../etc" })).toBeUndefined();
    expect(findingTarget({ title: "x", severity: "info" })).toBeUndefined();
  });

  it("hand the AI the finding as plain lines", () => {
    expect(findingText({ title: "磁盘 92%", severity: "critical", hostId: "h1", evidence: "/ 92%", fix: "清理日志" })).toBe("磁盘 92%\nhost: h1\nevidence: / 92%\nfix: 清理日志");
  });
});
