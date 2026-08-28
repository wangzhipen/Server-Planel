import { describe, expect, it } from "vitest";
import { providerID, providerIsEnabled, providerModel, selectAIProvider } from "@/api/v8";

describe("V8 Provider Registry client helpers", () => {
  it("selects the first enabled provider across runtime and managed lists", () => {
    const provider = selectAIProvider({ success: true, providers: [{ id: "disabled", enabled: false }], managed: [{ id: "managed", model: "MiniMax-M2.5", enabled: true }] });
    expect(providerID(provider)).toBe("managed");
    expect(providerModel(provider)).toBe("MiniMax-M2.5");
  });

  it("treats omitted enabled metadata as enabled without exposing credentials", () => {
    const provider = { id: "p1", model: "model", hasKey: true };
    expect(providerIsEnabled(provider)).toBe(true);
    expect(provider).not.toHaveProperty("apiKey");
  });

  it("does not select a disabled provider when no enabled provider exists", () => {
    expect(selectAIProvider({ success: true, providers: [{ id: "disabled", enabled: false }], managed: [] })).toBeUndefined();
  });
});
