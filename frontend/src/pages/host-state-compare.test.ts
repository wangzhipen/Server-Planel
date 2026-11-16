import { beforeEach, describe, expect, it, vi } from "vitest";
import { createTranslator } from "@/i18n";
import "@/i18n/pages/changes";
const { call, api } = vi.hoisted(() => ({ call: vi.fn(), api: { fail: "" } }));
vi.mock("@/api/v8", () => ({ v8Api: { call: (...args: unknown[]) => (api.fail ? Promise.reject({ message: api.fail }) : call(...args)) } }));
import { STATE_CATEGORIES, stateValue } from "@/pages/host-state-compare";
import { answerChange } from "@/pages/host-change-answer";

describe("change tracking (design C)", () => {
  beforeEach(() => { call.mockReset(); api.fail = ""; });

  it("shows configuration files as a digest that changed, never their contents", () => {
    const en = createTranslator("en-US");
    expect(stateValue("config", "changed", "ab12cd34ef56ab12 2048", en)).toBe("Digest changed");
    expect(stateValue("config", "added", "ab12cd34ef56ab12 2048", en)).toBe("2048");
    expect(stateValue("listen", "added", "sshd", en)).toBe("sshd");
    expect(stateValue("unit", "removed", undefined, en)).toBe("—");
  });

  it("names every state category in both languages", () => {
    for (const language of ["zh-CN", "en-US"] as const) {
      const t = createTranslator(language);
      for (const category of STATE_CATEGORIES) expect(t(`changes.cat_${category}`)).not.toBe(`changes.cat_${category}`);
      for (const source of ["panel", "system", "outside"]) expect(t(`changes.source_${source}`)).not.toBe(`changes.source_${source}`);
    }
  });

  it("answers for a change and leaves an empty reason out", async () => {
    call.mockResolvedValue({ success: true });
    await answerChange("h 1", "c1", "mine", "  ", true);
    expect(call).toHaveBeenCalledWith("POST", "/api/v8/hosts/h%201/asset-changes/c1/ack", { answer: "mine", note: undefined, ignoreFuture: true });
  });

  it("passes a refusal on to the caller", async () => {
    api.fail = "请写一句改动原因";
    const pending = answerChange("h1", "c1", "mine");
    const failure = await pending.then(() => null, (error: { message: string }) => error.message);
    expect(failure).toBe("请写一句改动原因");
  });
});
