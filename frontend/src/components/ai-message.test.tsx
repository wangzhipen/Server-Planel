import { describe, expect, it } from "vitest";
import { parseMarkdownBlocks } from "@/components/ai-message";

describe("AI markdown renderer blocks", () => {
  it("recognizes headings, lists, tables, quotes and fenced code", () => {
    const blocks = parseMarkdownBlocks("# 标题\n\n- 一\n- 二\n\n> 引用\n\n| 名称 | 状态 |\n| --- | --- |\n| api | ok |\n\n```go\nfmt.Println(1)\n```");
    expect(blocks.map((block) => block.kind)).toEqual(["heading", "list", "quote", "table", "code"]);
    expect(blocks[4]).toMatchObject({ language: "go", text: "fmt.Println(1)" });
  });
});
