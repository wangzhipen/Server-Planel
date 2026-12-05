import { describe, expect, it } from "vitest";
import { errorDetails } from "@/errors";

const zh = (key: string) => ({ "errors.server": "服务器暂时不可用，请稍后重试。", "errors.retrySuggestion": "请检查连接和权限后重试。", "errors.operationFailed": "操作失败。" } as Record<string, string>)[key] ?? key;

describe("errorDetails", () => {
  it("shows a known server phrase in Chinese", () => {
    const error = Object.assign(new Error("monitoring history is unavailable"), { status: 503, body: { message: "monitoring history is unavailable" } });
    expect(errorDetails(error, zh as never).reason).toContain("监控历史数据暂不可用");
  });
  it("falls back to the category when the server said nothing useful", () => {
    const error = Object.assign(new Error("V8 request failed: 503"), { status: 503 });
    expect(errorDetails(error, zh as never).reason).toBe("服务器暂时不可用，请稍后重试。");
  });
  it("explains a website whose config disappeared", () => {
    const message = "host operation failed: website config not found";
    const error = Object.assign(new Error(message), { status: 500, body: { message } });
    expect(errorDetails(error, zh as never).reason).toContain("找不到这个网站的配置文件");
  });
});
