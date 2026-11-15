import { describe, expect, it } from "vitest";
import { createTranslator } from "@/i18n";
import { restoreStageText } from "@/i18n/pages/restore-stages";

// Restore progress read "FILES_RESTORED → HEALTH_VERIFIED → COMPLETED" (found
// in acceptance, r390).
describe("restore stages", () => {
  it("are named in words, and unknown ones pass through", () => {
    const t = createTranslator("zh-CN");
    expect(["FILES_RESTORED", "HEALTH_VERIFIED", "COMPLETED"].map((step) => restoreStageText(step, t)).join(" → ")).toBe("文件已恢复 → 健康检查通过 → 完成");
    expect(restoreStageText("SOMETHING_NEW", t)).toBe("SOMETHING_NEW");
  });
});
