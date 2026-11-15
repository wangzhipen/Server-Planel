import { readFileSync } from "node:fs";
import { describe, expect, it } from "vitest";
import { appRelativePath } from "@/app/routes";

// A serverpanel:// link made from a copied page address (/app/probe) opened
// /app/app/probe, a missing page (found writing the client smoke test, r392).
describe("pages opened from a link", () => {
  it("open the same page whether the path carries /app or not", () => {
    expect(appRelativePath("/app/probe")).toBe("/probe");
    expect(appRelativePath("/probe")).toBe("/probe");
    const layout = readFileSync("src/desktop/shell/main-layout.tsx", "utf8");
    expect(layout).toContain('useNativeEvent("navigate", (event) => { if (typeof event.path === "string") actions.navigate(appRelativePath(event.path)); });');
  });
});
