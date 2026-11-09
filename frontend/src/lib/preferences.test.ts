import { beforeEach, describe, expect, it, vi } from "vitest";
import { adoptLook, applyPreferences, defaultPreferences, inQuietHours, loadPreferences, lookOf, type Preferences } from "./preferences";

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

describe("backdrops and the client's look", () => {
  // Just enough of a browser for the preference code: storage and <html>.
  beforeEach(() => {
    const store = new Map<string, string>();
    const root = { dataset: {} as Record<string, string>, classList: { toggle: () => undefined }, style: { fontSize: "" } };
    vi.stubGlobal("window", { localStorage: { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => void store.set(key, value) }, addEventListener: () => undefined });
    vi.stubGlobal("document", { documentElement: root, getElementById: () => ({ textContent: "" }), head: { appendChild: () => undefined } });
  });
  it("applies a backdrop with its kind, and drops unknown ones", () => {
    window.localStorage.setItem("server-panel-preferences", JSON.stringify({ backdrop: "mountains", aiAnswer: "paper" }));
    applyPreferences();
    expect(document.documentElement.dataset.backdrop).toBe("mountains");
    expect(document.documentElement.dataset.backdropKind).toBe("scenery");
    expect(document.documentElement.dataset.aiAnswer).toBe("paper");
    window.localStorage.setItem("server-panel-preferences", JSON.stringify({ backdrop: "volcano", aiAnswer: "loud" }));
    expect(loadPreferences()).toMatchObject({ backdrop: "", aiAnswer: "tinted" });
    applyPreferences();
    expect(document.documentElement.dataset.backdrop).toBeUndefined();
    expect(document.documentElement.dataset.backdropKind).toBeUndefined();
  });
  it("takes the client's look and keeps everything else", () => {
    window.localStorage.setItem("server-panel-preferences", JSON.stringify({ hour12: true, palette: "ocean" }));
    adoptLook({ palette: "", backdrop: "topo", aiAnswer: "outline" });
    expect(loadPreferences()).toMatchObject({ hour12: true, palette: "", backdrop: "topo", aiAnswer: "outline" });
    expect(lookOf(loadPreferences())).toEqual({ palette: "", backdrop: "topo", aiAnswer: "outline" });
    adoptLook(undefined);
    expect(loadPreferences().backdrop).toBe("topo");
  });
});
