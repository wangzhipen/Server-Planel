import { describe, expect, it } from "vitest";
import { usageRows } from "@/components/ai-conversation-usage";

describe("conversation usage by model (A10)", () => {
  it("keeps known purposes, puts the biggest spender first and survives junk", () => {
    const rows = usageRows([
      { providerId: "p", model: "cheap", purpose: "summary", requests: 3, tokens: 900 },
      { providerId: "p", model: "strong", purpose: "chat", requests: 5, tokens: 42000 },
      { model: "odd", purpose: "<script>", requests: "2", tokens: null },
      null,
    ]);
    expect(rows.map((row) => `${row.model}/${row.purpose}`)).toEqual(["strong/chat", "cheap/summary", "odd/chat", "/chat"]);
    expect(rows[2]).toMatchObject({ requests: 2, tokens: 0 });
    expect(usageRows(undefined)).toEqual([]);
    expect(usageRows({ not: "a list" })).toEqual([]);
  });
});
