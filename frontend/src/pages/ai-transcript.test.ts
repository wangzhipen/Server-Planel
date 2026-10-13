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
});
