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
    expect(lookOf(loadPreferences())).toEqual({ palette: "", backdrop: "topo", aiAnswer: "outline", photo: "", photoDark: "" });
    adoptLook(undefined);
    expect(loadPreferences().backdrop).toBe("topo");
  });
  it("puts a theme set's photos behind it, for light and dark", () => {
    const rules: string[] = [];
    vi.stubGlobal("document", { documentElement: document.documentElement, getElementById: () => ({ set textContent(value: string) { rules.push(value); } }), head: { appendChild: () => undefined } });
    window.localStorage.setItem("server-panel-preferences", JSON.stringify({ backdrop: "shanshui", photoDark: "nd1" }));
    applyPreferences();
    expect(document.documentElement.dataset.backdropKind).toBe("style");
    expect(rules.at(-1)).toContain('--bd-photo:url("/static/backdrops/s5.webp")');
    expect(rules.at(-1)).toContain(':root.dark{--bd-photo:url("/static/backdrops/nd1.webp")}');
    const id = "0123456789abcdef0123456789abcdef";
    window.localStorage.setItem("server-panel-preferences", JSON.stringify({ backdrop: "ins", photo: `custom-${id}`, photoDark: "../../etc" }));
    expect(loadPreferences()).toMatchObject({ photo: `custom-${id}`, photoDark: "" });
    applyPreferences();
    expect(rules.at(-1)).toContain(`/backdrop-photos/${id}`);
    expect(rules.at(-1)).toContain("/static/backdrops/id4.webp");
    // An uploaded photo stays with its panel; library photos travel.
    expect(lookOf(loadPreferences())).toMatchObject({ backdrop: "ins", photo: "", photoDark: "" });
    adoptLook({ backdrop: "ins", photo: "", photoDark: "n2" });
    expect(loadPreferences()).toMatchObject({ photo: `custom-${id}`, photoDark: "n2" });
    applyPreferences({ ...loadPreferences(), backdrop: "topo" });
    expect(document.documentElement.dataset.photo).toBeUndefined();
  });
});

describe("the settings catalog", () => {
  it("names exactly what applying a preference knows", async () => {
    const lean = await import("./preferences");
    const catalog = await import("./preferences-catalog");
    const keys = (value: object) => Object.keys(value).sort();
    expect(keys(catalog.backdrops)).toEqual(keys(lean.backdrops));
    for (const name of Object.keys(lean.backdrops) as (keyof typeof lean.backdrops)[]) expect(catalog.backdrops[name].kind).toBe(lean.backdrops[name].kind);
    expect(keys(catalog.backdropPhotos)).toEqual([...lean.backdropPhotoIds].sort());
    expect(keys(catalog.palettes)).toEqual([...lean.paletteNames].sort());
    expect(keys(catalog.aiAnswerStyles)).toEqual([...lean.aiAnswerNames].sort());
    expect(keys(catalog.accents)).toEqual(keys(lean.accents));
    for (const name of Object.keys(lean.accents) as (keyof typeof lean.accents)[]) {
      expect(catalog.accents[name].light).toBe(lean.accents[name].light);
      expect(catalog.accents[name].dark).toBe(lean.accents[name].dark);
    }
    for (const [set, pair] of Object.entries(lean.setPhotos)) for (const id of pair) expect(catalog.backdropPhotos[id]?.set).toBe(set);
  });
});
