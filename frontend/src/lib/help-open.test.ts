import { describe, expect, it } from "vitest";
import { manualTopic } from "@/lib/help-open";

describe("manual links in answers", () => {
  it("names a chapter and section", () => {
    expect(manualTopic("manual:hosts#terminal")).toEqual({ doc: "hosts", anchor: "terminal" });
    expect(manualTopic("manual:ai#mcp")).toEqual({ doc: "ai", anchor: "mcp" });
  });

  it("refuses anything else", () => {
    for (const href of ["manual:hosts", "manual:../x#y", "manual:Hosts#terminal", "manual:hosts#a b", "manual:hosts#x#y", "javascript:alert(1)", "panel:/alerts"]) {
      expect(manualTopic(href), href).toBeUndefined();
    }
  });
});
