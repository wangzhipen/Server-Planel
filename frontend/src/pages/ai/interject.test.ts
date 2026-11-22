import { describe, expect, it } from "vitest";
import { historyForModel, transcriptFromMessages } from "@/pages/ai/transcript";
import { isQuietRead } from "@/pages/ai/tool-cards";

describe("interjections in the transcript", () => {
  const rows = [
    { id: "m1", role: "user", content: "检查主机" },
    { role: "tool", content: JSON.stringify({ toolName: "linux.host.info", status: "success", result: { ok: true }, offset: 4 }) },
    { role: "tool", content: JSON.stringify({ toolName: "user_interjection", status: "success", result: { id: "ij_1", text: "也看看磁盘" }, offset: 9 }) },
    { id: "m2", role: "assistant", content: "先看主机信息。磁盘也正常。" },
  ];
  it("shows a read interjection where the answer read it", () => {
    const items = transcriptFromMessages(rows);
    const names = items.map((item) => item.tool?.toolName || item.role);
    expect(names.indexOf("user_interjection")).toBeGreaterThan(names.indexOf("linux.host.info"));
    expect(items[items.length - 1].role).toBe("assistant");
    expect(isQuietRead(items.find((item) => item.tool?.toolName === "user_interjection"))).toBe(false);
  });
  it("sends it to the model as the person's message, not as evidence", () => {
    const history = historyForModel(transcriptFromMessages(rows));
    expect(history.some((turn) => turn.role === "user" && turn.content === "也看看磁盘")).toBe(true);
    expect(history.some((turn) => turn.content.includes("[已获取 user_interjection"))).toBe(false);
  });
});
