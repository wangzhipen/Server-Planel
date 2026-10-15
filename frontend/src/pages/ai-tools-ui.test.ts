import { describe, expect, it } from "vitest";
import { displayText, tokenLabel, transcriptFromMessages, transcriptMarkdown, undoTargets, type ToolCall } from "@/pages/ai-assistant-page";

const tx = (zh: string) => zh;

describe("AI page helpers", () => {
  it("offers undo for confirmed edits, alone or inside a plan", () => {
    const edit: ToolCall = { toolName: "config_edit", status: "confirmation_required", resolution: "confirmed", result: { hostId: "h1", result: { hostId: "h1", path: "/etc/nginx/nginx.conf", backup: "/var/backups/server-panel/ai-edits/20261015-135011/etc/nginx/nginx.conf", verified: true } } };
    expect(undoTargets(edit)).toEqual([{ hostId: "h1", path: "/etc/nginx/nginx.conf", backup: "/var/backups/server-panel/ai-edits/20261015-135011/etc/nginx/nginx.conf" }]);
    const plan: ToolCall = { toolName: "plan_submit", status: "confirmation_required", resolution: "confirmed", result: { hostId: "h1", result: { steps: [
      { tool: "config_edit", status: "success", result: { path: "/tmp/new.conf", created: true, verified: true, hostId: "h1" } },
      { tool: "host_exec", status: "success", result: {} },
      { tool: "config_edit", status: "failed" },
    ] } } };
    expect(undoTargets(plan)).toEqual([{ hostId: "h1", path: "/tmp/new.conf", created: true }]);
    expect(undoTargets({ ...edit, resolution: undefined })).toEqual([]);
    expect(undoTargets({ ...edit, result: { result: { path: "/x", verified: false, backup: "/b" } } })).toEqual([]);
  });

  it("hides the server's please-approve line and keeps the rest", () => {
    const line = "已生成待确认的操作，请在上方卡片中核对后点击「确认执行」；执行结果会自动发回给我继续分析。";
    expect(displayText(`先读取配置。\n\n${line}`)).toBe("先读取配置。");
    expect(displayText(line)).toBe("");
    expect(displayText("普通回答")).toBe("普通回答");
  });

  it("carries stored tokens to the answer and formats them", () => {
    const items = transcriptFromMessages([{ role: "user", content: "hi" }, { role: "assistant", content: "hello", tokens: 1530 }]);
    expect(items[1].tokens).toBe(1530);
    expect(tokenLabel(1530)).toBe("1.5k");
    expect(tokenLabel(980)).toBe("980");
  });

  it("exports a readable Markdown record", () => {
    const items = transcriptFromMessages([
      { role: "user", content: "重启 nginx" },
      { role: "tool", content: JSON.stringify({ toolName: "host_service_action", status: "confirmation_required", offset: 0, result: { hostId: "h1", summary: "重启 nginx" } }) },
      { role: "assistant", content: "已生成待确认的操作，请在上方卡片中核对后点击「确认执行」；执行结果会自动发回给我继续分析。" },
    ]);
    const markdown = transcriptMarkdown("nginx", items, tx, (id) => (id === "h1" ? "web01" : ""), new Date(0));
    expect(markdown).toContain("# nginx");
    expect(markdown).toContain("## 提问\n\n重启 nginx");
    expect(markdown).toContain("· web01 ·");
    expect(markdown).not.toContain("确认执行」");
  });
});
