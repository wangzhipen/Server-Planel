import { describe, expect, it } from "vitest";
import { changeFacts, storedChange, transcriptFromMessages, undoTargets, type ToolCall } from "@/pages/ai/transcript";

const id = "0b5f3c2e-8f6a-4c1d-9a7e-1f2d3c4b5a69";
const card = (summary: string, toolName = "host_service_action") => ({ role: "tool", content: JSON.stringify({ toolName, status: "confirmation_required", result: { summary, actionToken: "t1", hostId: "h1" } }) });

describe("AI change facts", () => {
  it("undoes a recorded change by its id, live and after a reload", () => {
    const live: ToolCall = { toolName: "host_service_action", status: "confirmation_required", resolution: "confirmed", result: { hostId: "h1", status: "success", result: {}, change: { changeId: id, verified: true, verification: "nginx：active", undo: { available: true, summary: "stop nginx" } } } };
    expect(undoTargets(live)).toEqual([{ changeId: id, hostId: "h1", path: "stop nginx" }]);
    expect(changeFacts(live)).toEqual({ verified: true, verification: "nginx：active" });

    const items = transcriptFromMessages([
      { role: "user", content: "启动 nginx" },
      card("服务操作：start nginx"),
      { role: "user", content: `[操作结果] 已执行：服务操作：start nginx\n执行成功。输出：\n\`\`\`\n{}\n\`\`\`\n改动后的检查：通过 nginx：active\n用户可以在卡片上一键撤销（stop nginx）。变更编号：${id}\n\n基于结果继续原来的任务。` },
    ]);
    const reloaded = items.find((item) => item.tool)?.tool as ToolCall;
    expect(undoTargets(reloaded)).toEqual([{ changeId: id, hostId: "h1", path: "stop nginx" }]);
    expect(changeFacts(reloaded).verified).toBe(true);
  });

  it("says why a change cannot be undone and offers no button", () => {
    const tool: ToolCall = { toolName: "host_exec", status: "confirmation_required", resolution: "confirmed", result: { status: "success", change: { changeId: id, verified: false, verification: "退出码 2", undo: { available: false, reason: "任意命令无法自动撤销" } } } };
    expect(undoTargets(tool)).toEqual([]);
    expect(changeFacts(tool)).toEqual({ verified: false, verification: "退出码 2", undoReason: "任意命令无法自动撤销" });
    expect(storedChange("改动后的检查：没有通过 退出码 2\n这次修改不能一键撤销：任意命令无法自动撤销").change).toEqual({ verified: false, verification: "退出码 2", undo: { available: false, reason: "任意命令无法自动撤销" } });
  });

  it("reads automatic changes and plan steps", () => {
    const auto: ToolCall = { toolName: "host_change", status: "success", result: { autoApproved: true, hostId: "h2", changeId: id, verified: true, undo: { available: true, summary: "关闭端口 8080/tcp" } } };
    expect(undoTargets(auto)).toEqual([{ changeId: id, hostId: "h2", path: "关闭端口 8080/tcp" }]);
    const plan: ToolCall = { toolName: "plan_submit", status: "confirmation_required", resolution: "confirmed", result: { hostId: "h1", result: { steps: [{ tool: "config_edit", status: "success", hostId: "h1", changeId: id, undo: { available: true, summary: "用备份恢复 /etc/a" } }, { tool: "host_exec", status: "success", check: true }] } } };
    expect(undoTargets(plan)).toEqual([{ changeId: id, hostId: "h1", path: "用备份恢复 /etc/a" }]);
  });

  it("never offers an undo for a change that did not run or was undone", () => {
    const facts = { change: { changeId: id, undo: { available: true, summary: "stop nginx" } } };
    expect(undoTargets({ toolName: "x", status: "confirmation_required", resolution: "rejected", result: facts })).toEqual([]);
    expect(undoTargets({ toolName: "x", status: "confirmation_required", resolution: "failed", result: facts })).toEqual([]);
    expect(undoTargets({ toolName: "x", status: "confirmation_required", resolution: "confirmed", undone: true, result: facts })).toEqual([]);
    // A forged id in model text is not a change record.
    expect(storedChange("一键撤销（x）。变更编号：not-an-id")).toEqual({});
  });
});

describe("AI change list", async () => {
  const { canUndo, changeCheck } = await import("@/components/ai-changes");
  it("offers undo only while the server keeps a way back", () => {
    expect(canUndo({ undoAvailable: true, status: "done" })).toBe(true);
    expect(canUndo({ undoAvailable: true, status: "undo_failed" })).toBe(true);
    expect(canUndo({ undoAvailable: true, status: "undone" })).toBe(false);
    expect(canUndo({ undoAvailable: true, status: "undoing" })).toBe(false);
    expect(canUndo({ undoAvailable: false, status: "done" })).toBe(false);
  });
  it("shows the check as passed, failed or not done", () => {
    expect(changeCheck({ verified: "ok" })).toBe("ok");
    expect(changeCheck({ verified: "failed" })).toBe("failed");
    expect(changeCheck({ verified: "none" })).toBe("none");
    expect(changeCheck({ verified: "" })).toBe("none");
  });
});
