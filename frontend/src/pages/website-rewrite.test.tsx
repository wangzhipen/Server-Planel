import { describe, expect, it } from "vitest";
import { rewriteCount, rewriteFromSettings, rewritePayload } from "./website-rewrite";

describe("site rewrite settings", () => {
  it("reads saved settings, treating unknown or custom templates as none", () => {
    expect(rewriteFromSettings({ template: "thinkphp", custom: "return 403;" }, []).template).toBe("thinkphp");
    expect(rewriteFromSettings({ template: "custom", custom: "return 403;" }).template).toBe("none");
    expect(rewriteFromSettings().paths).toEqual([]);
  });

  it("sends custom lines alone as the custom template and drops blank rules", () => {
    const state = { template: "none" as const, custom: " return 403; ", paths: [{ from: " /old ", to: "/new", code: 301, prefix: false }, { from: "", to: "", code: 301, prefix: false }] };
    expect(rewritePayload(state)).toEqual({ rewrite: { template: "custom", custom: "return 403;" }, paths: [{ from: "/old", to: "/new", code: 301, prefix: false }] });
    expect(rewritePayload({ template: "none", custom: "", paths: [] })).toEqual({ rewrite: null, paths: [] });
    expect(rewritePayload({ template: "spa", custom: "", paths: [] }).rewrite).toEqual({ template: "spa", custom: "" });
    expect(rewriteCount(state)).toBe(2);
  });
});
