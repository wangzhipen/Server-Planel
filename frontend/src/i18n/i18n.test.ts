import { beforeAll, describe, expect, it } from "vitest";
import { createTranslator, LANGUAGE_MANIFEST, loadLanguage } from "@/i18n";

beforeAll(() => loadLanguage("en-US"));
import { errorMessage, toAppError } from "@/errors";
import { statusLabel } from "@/i18n/status";

describe("中文产品化词典", () => {
  it("defaults to simplified Chinese and interpolates values", () => {
    const t = createTranslator();
    expect(LANGUAGE_MANIFEST.defaultLanguage).toBe("zh-CN");
    expect(t("services.capabilityCount", { count: 3 })).toBe("3 项 Agent 能力");
    expect(statusLabel("running", t)).toBe("运行中");
  });

  it("supports the English dictionary without changing the public keys", () => {
    const t = createTranslator("en-US");
    expect(t("nav.dashboard.label")).toBe("Overview");
    expect(t("errors.forbidden")).toContain("permission");
  });

  it("maps API permission and network failures to safe user messages", () => {
    expect(toAppError(new Error("API request failed (403)"))).toMatchObject({ code: "PERMISSION_DENIED", status: 403 });
    expect(errorMessage(new Error("Failed to fetch"), createTranslator())).toBe("网络连接失败，请检查面板服务。");
    const t = createTranslator();
    expect(errorMessage(new Error("V8 request failed: 403: permission denied"), t)).toBe(t("errors.forbidden"));
    expect(errorMessage({ status: 400, message: "invalid host metadata" }, t)).toBe(t("errors.invalidRequest"));
    expect(toAppError({ status: 429, message: "rate limit exceeded" })).toMatchObject({ code: "RATE_LIMITED", status: 429 });
    expect(errorMessage({ status: 429, message: "rate limit exceeded" }, t)).toBe("请求过于频繁，请稍后重试。");
  });

  it("keeps sanitized V8 response details for actionable dependency errors", () => {
    const error = Object.assign(new Error("V8 request failed: 424"), {
      status: 424,
      body: { message: "selected database engine is not installed on the target host" },
    });
    expect(errorMessage(error, createTranslator())).toContain("selected database engine is not installed");
  });

  it("classifies structured provider quota errors and transfer states", () => {
    expect(toAppError({ status: 403, body: { error: { code: "insufficient_quota" } } })).toMatchObject({ code: "AI_PROVIDER_QUOTA", status: 403 });
    expect(statusLabel("queued", createTranslator())).toBe("排队中");
    expect(statusLabel("interrupted", createTranslator())).toBe("已中断");
  });
});
