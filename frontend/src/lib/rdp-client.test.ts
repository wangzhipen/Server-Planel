import { describe, expect, it } from "vitest";
import { rdpPhysicalSize } from "@/lib/rdp-client";

describe("rdpPhysicalSize", () => {
  it("keeps 1x 1080p dimensions aligned to even pixels at 96 DPI", () => {
    expect(rdpPhysicalSize(1921, 1081, 1)).toEqual({ width: 1920, height: 1080, dpi: 96 });
  });

  it("scales 2x Retina 4K viewport to native 3840x2160 at 192 DPI without blur", () => {
    expect(rdpPhysicalSize(1920, 1080, 2)).toEqual({ width: 3840, height: 2160, dpi: 192 });
  });

  it("clamps 3x HiDPI dimensions to 4K UHD and 288 DPI", () => {
    expect(rdpPhysicalSize(1600, 900, 3)).toEqual({ width: 3840, height: 2160, dpi: 288 });
  });

  it("enforces minimum bounds for tiny containers", () => {
    expect(rdpPhysicalSize(400, 300, 1)).toEqual({ width: 800, height: 600, dpi: 96 });
  });
});
