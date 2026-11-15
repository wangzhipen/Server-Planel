import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/ai-notice";
import { freshWaiting, goneWaiting, waitingNotice } from "@/desktop/shell/tray-waiting";
import type { WaitingAction } from "@/components/inbox-waiting";

const now = Date.parse("2026-11-13T10:00:00Z");
const item = (id: string, minutesAgo: number, risk = "L2"): WaitingAction => ({ id, tool: "host_service_action", hostId: "h1", summary: "重启服务：nginx\n原因：配置已更新\n第三行\n第四行", risk, createdAt: new Date(now - minutesAgo * 60_000).toISOString(), expiresAt: new Date(now + 3600_000).toISOString() });

describe("AI changes in the notification card (CA7)", () => {
  it("announces each change once, and at start only the recent ones", () => {
    const seen = new Set<string>();
    expect(freshWaiting([item("old", 60), item("new", 2)], seen, true, now).map((entry) => entry.id)).toEqual(["new"]);
    expect(freshWaiting([item("old", 60), item("new", 2), item("later", 0)], seen, false, now).map((entry) => entry.id)).toEqual(["later"]);
    expect(freshWaiting([item("later", 0)], seen, false, now)).toEqual([]);
  });

  it("names the action and the host, and marks a high-risk change", () => {
    const t = createTranslator("zh-CN");
    const notice = waitingNotice(item("act_1", 1), t, () => "web01");
    expect(notice).toMatchObject({ t: "aiNotice", id: "act_1", risk: "L2", title: "AI 等你确认：重启服务：nginx" });
    expect(notice.body).toBe("主机：web01\n原因：配置已更新\n第三行");
    const high = waitingNotice(item("act_2", 1, "l3"), t, () => "web01");
    expect(high.risk).toBe("L3");
    expect(high.title).toContain("高危");
  });

  // A card stayed after its change was handled in the page (found in acceptance, r390).
  it("withdraws announced changes that are no longer waiting", () => {
    const announced = new Set(["act_1", "act_2"]);
    expect(goneWaiting([item("act_2", 1)], announced)).toEqual(["act_1"]);
    expect([...announced]).toEqual(["act_2"]);
    expect(goneWaiting([item("act_2", 1)], announced)).toEqual([]);
    expect(goneWaiting([], announced)).toEqual(["act_2"]);
  });
});
