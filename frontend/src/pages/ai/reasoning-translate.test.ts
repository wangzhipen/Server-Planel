import { describe, expect, it } from "vitest";
import { reasoningNeedsTranslation } from "./tool-cards";

describe("reasoning translation", () => {
  it("translates English reasoning and leaves Chinese alone", () => {
    expect(reasoningNeedsTranslation("**Checking the panel API catalog**\n\nI need to read the hosts module before answering.")).toBe(true);
    expect(reasoningNeedsTranslation("先用 host_diagnose 查看 5173db-server 的资源和失败服务，再看 nginx 日志。")).toBe(false);
    expect(reasoningNeedsTranslation("ok")).toBe(false);
  });
});
