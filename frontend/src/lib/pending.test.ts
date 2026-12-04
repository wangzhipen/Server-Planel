import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/pending";
import { actAllowed, pendingItems, rolloutsNeedingYou, ROLLOUT_NAME, unackedAlerts, type RolloutTask } from "@/lib/pending";
import { trayPending } from "@/desktop/shell/tray-pending";
import type { WaitingAction } from "@/components/inbox-waiting";

const now = Date.parse("2026-12-04T10:00:00Z");
const ago = (hours: number) => new Date(now - hours * 3600_000).toISOString();
const rollout = (id: string, status: string, hours = 1, extra: Partial<RolloutTask> = {}): RolloutTask => ({ id, name: `安全中心 · ${ROLLOUT_NAME}（3 台主机）`, status, createdAt: ago(hours + 1), finishedAt: status === "running" ? undefined : ago(hours), ...extra });
const waiting = (id: string, risk = "L2"): WaitingAction => ({ id, tool: "host_service_action", hostId: "h1", summary: "重启服务：nginx\n原因：配置更新", risk, createdAt: ago(0), expiresAt: ago(-1) });

describe("waiting for me (C-11)", () => {
  it("keeps running rollouts and recent stopped ones nobody retried", () => {
    const tasks = [
      rollout("run", "running"),
      rollout("stop", "failed", 2),
      rollout("old", "interrupted", 24 * 5),
      rollout("retried", "failed", 3),
      rollout("retry", "success", 1, { retryOf: "retried" }),
      rollout("ok", "success"),
      { ...rollout("other", "failed"), name: "安全中心 · 安装 fail2ban" },
    ];
    expect(rolloutsNeedingYou(tasks, now).map((task) => task.id)).toEqual(["run", "stop"]);
  });

  it("lists what waits on a decision first, with one step each", () => {
    const t = createTranslator("zh-CN");
    const items = pendingItems({
      alerts: unackedAlerts([{ id: "a1", title: "CPU 高", level: "critical", state: "firing" }, { id: "a2", title: "已确认", state: "firing", ackBy: "joan" }, { id: "a3", title: "恢复", state: "resolved" }]),
      waiting: [waiting("w1"), waiting("w2", "L3")],
      approvals: [{ id: "m1", tool: "host_exec", tokenName: "Cursor", summary: "运行 df -h", status: "pending" }],
      rollouts: [rollout("run", "running", 1, { progress: 40 }), rollout("stop", "failed")],
    }, t);
    expect(items.map((item) => `${item.kind}:${item.id}`)).toEqual(["ai:w1", "ai:w2", "mcp:m1", "rollout:stop", "alert:a1", "rollout:run"]);
    expect(items[0]).toMatchObject({ title: "AI 修改：重启服务：nginx", acts: ["approve", "reject", "open"] });
    // A high-risk change is never approved from the list.
    expect(items[1].acts).toEqual(["open", "reject"]);
    expect(items[2].title).toBe("Cursor 请求：运行 df -h");
    expect(items[3].acts).toEqual(["retry", "open"]);
    expect(items[4]).toMatchObject({ title: "严重告警：CPU 高", acts: ["ack", "open"] });
    expect(items[5]).toMatchObject({ title: "Agent 升级进行中（40%）", acts: ["cancel", "open"] });
    expect(actAllowed(items[1], "approve")).toBe(false);
    expect(actAllowed(items[4], "ack")).toBe(true);
    expect(actAllowed(undefined, "ack")).toBe(false);
  });

  it("keeps the tray list short and sends only what the menu shows", () => {
    const t = createTranslator("en-US");
    const many = Array.from({ length: 20 }, (_, index) => ({ id: `a${index}`, title: `disk ${"x".repeat(200)}`, state: "firing" }));
    const items = pendingItems({ alerts: many, waiting: [], approvals: [], rollouts: [] }, t);
    expect(items).toHaveLength(12);
    expect(items[0].title.length).toBeLessThanOrEqual(80);
    expect(trayPending(items.slice(0, 1))).toEqual({ t: "trayPending", items: [{ id: "a0", kind: "alert", title: items[0].title, acts: ["ack", "open"] }] });
  });
});
