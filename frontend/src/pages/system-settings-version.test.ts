import { describe, expect, it } from "vitest";
import { productVersion } from "./system-settings";

describe("productVersion", () => {
  it("joins the product version with the build number", () => {
    expect(productVersion("1.0.0-rc.1", "v1.0.0-ab12cd3-r368")).toBe("1.0.0-rc.1 (r368)");
    expect(productVersion("1.0.0", "v1.0.0-ab12cd3-r400+12ab")).toBe("1.0.0 (r400)");
  });
  it("falls back to whatever is known", () => {
    expect(productVersion("", "v1.1.0-ab12cd3-r367")).toBe("v1.1.0-ab12cd3-r367");
    expect(productVersion("1.0.0-rc.1", "development")).toBe("1.0.0-rc.1");
    expect(productVersion(undefined, undefined)).toBe("");
  });
});
