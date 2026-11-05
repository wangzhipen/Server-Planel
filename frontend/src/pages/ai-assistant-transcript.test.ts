import { describe, expect, it } from "vitest";
import { displayText, historyForModel, transcriptFromMessages, undoTargets, type ToolCall } from "@/pages/ai-assistant-page";

const card = (summary: string) => ({ role: "tool", content: JSON.stringify({ toolName: "config_edit", status: "confirmation_required", result: { summary, actionToken: "t1", hostId: "h1" } }) });

describe("assistant transcript", () => {
  it("puts a stored result back on its card instead of a message", () => {
    const edit = JSON.stringify({ verified: true, path: "/etc/a.conf", backup: "/etc/a.conf.bak", hostId: "h1" });
    const items = transcriptFromMessages([
      { role: "user", content: "改配置" },
      card("修改 /etc/a.conf"),
      { role: "assistant", content: "好的" },
      { role: "user", content: `[操作结果] 已执行：修改 /etc/a.conf\n执行成功。输出：\n\`\`\`\n${edit}\n\`\`\`\n\n基于结果继续原来的任务。` },
    ]);
    const tool = items.find((item) => item.tool)?.tool as ToolCall;
    expect(tool.resolution).toBe("confirmed");
    expect(undoTargets(tool)[0]).toMatchObject({ path: "/etc/a.conf", backup: "/etc/a.conf.bak" });
    expect(items.find((item) => item.role === "note")?.silent).toBe(true);
  });

  it("settles each card when several were approved together", () => {
    const items = transcriptFromMessages([
      { role: "user", content: "两件事" },
      card("改 A"),
      card("改 B"),
      { role: "assistant", content: "" },
      { role: "user", content: "[操作结果] 已执行：改 A\n执行成功。输出：\n```\n{}\n```\n\n[操作结果] 执行失败：改 B\n执行失败。错误：disk full\n\n说明失败原因" },
    ]);
    const tools = items.filter((item) => item.tool).map((item) => item.tool as ToolCall);
    expect(tools.map((tool) => tool.resolution)).toEqual(["confirmed", "failed"]);
    expect((tools[1].result as Record<string, unknown>).error).toBe("disk full");
  });

  it("remembers a rejected card, and tells the model", () => {
    const items = transcriptFromMessages([
      { role: "user", content: "删掉" },
      card("删除 /tmp/x"),
      { role: "assistant", content: "" },
      { role: "user", content: "[操作结果] 已拒绝：删除 /tmp/x\n用户拒绝了这个操作，没有执行。不要再次提出。" },
    ]);
    expect(items.find((item) => item.tool)?.tool?.resolution).toBe("rejected");
    expect(historyForModel(items).some((turn) => turn.content.includes("rejected by the user"))).toBe(true);
  });

  it("does not show tool calls a model wrote out as text", () => {
    expect(displayText("好的。<｜｜DSML｜｜ calls>\n<｜｜DSML｜｜ invoke name=\"x\">")).toBe("好的。");
    expect(displayText("前面<tool_call>{\"name\":\"x\"}</tool_call>后面")).toBe("前面后面");
    expect(displayText("a < b 和 <html> 不受影响")).toBe("a < b 和 <html> 不受影响");
  });
});
it("keeps transcript and expires historical confirmations at a persisted host boundary",()=>{
 const items=transcriptFromMessages([{role:"user",content:"old question"},card("old-host action"),{role:"user",content:"[scope-change] 已切换到 web02"},{role:"user",content:"new question"}]);
 expect(items.find(item=>item.tool)?.tool?.resolution).toBe("expired");
 expect(items.filter(item=>item.role==="user").map(item=>item.content)).toEqual(["old question","new question"]);
 expect(items.some(item=>item.role==="note"&&item.content.includes("web02"))).toBe(true);
});
