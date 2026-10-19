import { describe, expect, it } from "vitest";
import { historyForModel, transcriptFromMessages } from "@/pages/ai-assistant-page";

const tool = (name: string, offset?: number) => ({ role: "tool", content: JSON.stringify({ toolName: name, status: "success", offset, result: {} }) });

describe("transcriptFromMessages", () => {
  it("lays a stored answer out around its tool cards in the order it was written", () => {
    const answer = "我先拉取概览。\n\n只有一台主机，继续体检。\n\n结论：一切正常。";
    const first = "我先拉取概览。".length;
    const second = "我先拉取概览。\n\n只有一台主机，继续体检。".length;
    const items = transcriptFromMessages([
      { role: "user", content: "检查服务器" },
      tool("panel.overview", first),
      tool("host.inspect", second),
      { role: "assistant", content: answer },
    ]);
    expect(items.map((item) => item.role === "tool" ? `tool:${item.tool?.toolName}` : `${item.role}:${item.content}`)).toEqual([
      "user:检查服务器",
      "assistant:我先拉取概览。",
      "tool:panel.overview",
      "assistant:只有一台主机，继续体检。",
      "tool:host.inspect",
      "assistant:结论：一切正常。",
    ]);
  });

  it("keeps older tool rows without an offset above the answer", () => {
    const items = transcriptFromMessages([{ role: "user", content: "q" }, tool("a"), { role: "assistant", content: "answer" }]);
    expect(items.map((item) => item.role)).toEqual(["user", "tool", "assistant"]);
  });
});

describe("historyForModel", () => {
  it("sends an answer written around tool calls as one assistant turn", () => {
    const history = historyForModel([
      { key: "1", role: "user", content: "q" },
      { key: "2", role: "assistant", content: "part one" },
      { key: "3", role: "tool", content: "" },
      { key: "4", role: "assistant", content: "part two" },
    ]);
    expect(history).toEqual([{ role: "user", content: "q" }, { role: "assistant", content: "part one\n\npart two" }]);
  });

  it("carries what earlier tools found so a follow-up does not collect it again", () => {
    const history = historyForModel([
      { key: "1", role: "user", content: "检查服务器" },
      { key: "2", role: "assistant", content: "先看磁盘。" },
      { key: "3", role: "tool", content: "", tool: { toolName: "host_diagnose", status: "success", host: "web01", result: { report: "== disk\n/dev/vda1 91%" } } },
      { key: "4", role: "tool", content: "", tool: { toolName: "host_exec", status: "confirmation_required", result: { summary: "rm" } } },
      { key: "5", role: "user", content: "继续" },
    ]);
    expect(history[1].content).toContain("[已获取 host_diagnose@web01] == disk /dev/vda1 91%");
    expect(history[1].content).not.toContain("rm");
    expect(history[2]).toEqual({ role: "user", content: "继续" });
  });

  it("settles a confirmed card from its follow-up note and expires stale ones", () => {
    const pending = (summary: string, expiresAt: string) => JSON.stringify({ toolName: "host_exec", status: "confirmation_required", offset: 0, result: { summary, expiresAt, confirmationToken: "t" } });
    const future = new Date(Date.now() + 60_000).toISOString();
    const items = transcriptFromMessages([
      { role: "user", content: "q" },
      { role: "tool", content: pending("执行命令：ps aux", future) },
      { role: "assistant", content: "a" },
      { role: "user", content: "[操作结果] 已执行：执行命令：ps aux" + String.fromCharCode(10) + "output" },
      { role: "tool", content: pending("执行命令：free -m", "2020-01-01T00:00:00Z") },
      { role: "assistant", content: "b" },
      { role: "user", content: "q" },
      { role: "assistant", content: "c" },
    ]);
    const tools = items.filter((item) => item.tool).map((item) => item.tool?.resolution);
    expect(tools).toEqual(["confirmed", "expired"]);
    expect(items.filter((item) => item.role === "user")).toHaveLength(2);
  });
});
