import { describe, expect, it } from "vitest";
import { clock } from "./desktop-recordings";

describe("clock", () => {
  it("formats playback positions", () => {
    expect(clock(0)).toBe("0:00");
    expect(clock(65_400)).toBe("1:05");
    expect(clock(3_725_000)).toBe("1:02:05");
    expect(clock(-5)).toBe("0:00");
  });
});
