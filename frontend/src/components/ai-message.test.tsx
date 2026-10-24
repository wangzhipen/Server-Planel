import { describe, expect, it } from "vitest";
import {
  parseMarkdownBlocks,
  parseStructuredResult,
  safeHref,
} from "@/components/ai-message";

describe("AI markdown renderer blocks", () => {
  it("recognizes headings, lists, tables, quotes and fenced code", () => {
    const blocks = parseMarkdownBlocks(
      "# 标题\n\n- 一\n- 二\n\n> 引用\n\n| 名称 | 状态 |\n| --- | --- |\n| api | ok |\n\n```go\nfmt.Println(1)\n```",
    );
    expect(blocks.map((block) => block.kind)).toEqual([
      "heading",
      "list",
      "quote",
      "table",
      "code",
    ]);
    expect(blocks[4]).toMatchObject({ language: "go", text: "fmt.Println(1)" });
  });

  it("keeps code fenced under a list item as code, with numbering resumed", () => {
    const blocks = parseMarkdownBlocks(
      "1. 安装：\n   ```bash\n   dnf install -y *nginx* && echo __ok__\n     -y\n   ```\n2. 启动\n\n```nginx.conf\nserver { listen 80; }\n```\n```\n\u001b[32mactive\u001b[0m\n```",
    );
    expect(blocks.map((block) => block.kind)).toEqual(["list", "code", "list", "code", "code"]);
    expect(blocks[1]).toMatchObject({ language: "bash", text: "dnf install -y *nginx* && echo __ok__\n  -y" });
    expect(blocks[2]).toMatchObject({ ordered: true, start: 2 });
    expect(blocks[3]).toMatchObject({ language: "nginx.conf", text: "server { listen 80; }" });
    expect(blocks[4]).toMatchObject({ text: "active" });
  });

  it("recognizes structured diagnostics without losing raw fields", () => {
    const result = parseStructuredResult(
      JSON.stringify({
        summary: "CPU 高",
        severity: "P1",
        evidence: [{ metric: "cpu", value: 93, unit: "%" }],
        recommendations: [{ title: "观察", readOnly: true }],
        rawReport: "原始报告",
      }),
    );
    expect(result?.severity).toBe("P1");
    expect(result?.evidence?.[0]).toMatchObject({ metric: "cpu", value: 93 });
    expect(result?.rawReport).toBe("原始报告");
    expect(parseStructuredResult("<script>alert(1)</script>")).toBeUndefined();
  });

  it("keeps escaped pipes inside a table cell", () => {
    const [table] = parseMarkdownBlocks(
      "| Key | Value |\n| --- | --- |\n| mode | read\\|write |",
    );
    expect(table).toMatchObject({
      kind: "table",
      rows: [["mode", "read|write"]],
    });
  });

  it("builds nested list nodes and thematic breaks", () => {
    const blocks = parseMarkdownBlocks(
      "- parent\n  - child\n    1. nested\n\n---\n\ntext",
    );
    expect(blocks.map((block) => block.kind)).toEqual([
      "list",
      "thematicBreak",
      "paragraph",
    ]);
    expect(blocks[0]).toMatchObject({
      items: [
        {
          text: "parent",
          children: [
            { items: [{ text: "child", children: [{ ordered: true }] }] },
          ],
        },
      ],
    });
  });

  it("allows only web links in AI output", () => {
    expect(safeHref("https://example.com")).toBe("https://example.com/");
    expect(safeHref("mailto:ops@example.com")).toBeUndefined();
    expect(safeHref("javascript:alert(1)")).toBeUndefined();
  });
});

describe("AI markdown inline emphasis", () => {
  it("keeps underscores inside identifiers and still splits out _emphasis_", async () => {
    const { inlineTokens } = await import("./ai-message");
    expect(inlineTokens("用 host_job_start 和 config_edit")).toEqual(["用 host_job_start 和 config_edit"]);
    expect(inlineTokens("这是 _重点_ 和 __加粗__")).toEqual(["这是 ", "_重点_", " 和 ", "__加粗__"]);
  });
});
