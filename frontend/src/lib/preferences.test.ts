import { describe, expect, it } from "vitest";
import { defaultPreferences, inQuietHours, type Preferences } from "./preferences";

const at = (hours: number, minutes = 0) => new Date(2026, 9, 21, hours, minutes);

describe("quiet hours", () => {
  it("wrap past midnight", () => {
    const value: Preferences = { ...defaultPreferences, quietHours: true, quietStart: "22:00", quietEnd: "07:00" };
    expect(inQuietHours(value, at(23, 30))).toBe(true);
    expect(inQuietHours(value, at(3))).toBe(true);
    expect(inQuietHours(value, at(7))).toBe(false);
    expect(inQuietHours(value, at(12))).toBe(false);
  });

  it("work within a day and stay off when disabled", () => {
    const value: Preferences = { ...defaultPreferences, quietHours: true, quietStart: "12:00", quietEnd: "13:30" };
    expect(inQuietHours(value, at(12, 45))).toBe(true);
    expect(inQuietHours(value, at(13, 30))).toBe(false);
    expect(inQuietHours({ ...value, quietHours: false }, at(12, 45))).toBe(false);
  });
});
