import { useEffect, useState } from "react";

/**
 * Per-browser interface preferences (Settings → General / Appearance /
 * Notifications / Security). Like the theme and language they live in this
 * browser only; every value takes effect at once.
 */
export type Preferences = {
  /** "" follows the panel default chosen by an administrator. */
  palette: PaletteName | "";
  /** "auto" uses the theme's own accent. */
  accent: AccentName | "auto";
  /** A picture behind the panel and the sign-in screens; "" is the plain page colour. */
  backdrop: BackdropName | "";
  /** A theme set's photographs for light and dark: a library photo
   * (backdropPhotoIds), "custom-<id>" for one uploaded to this panel, or "" for
   * the set's own. */
  photo: string;
  photoDark: string;
  /** How AI answers are set off from the page. */
  aiAnswer: AIAnswerStyle;
  fontScale: "sm" | "md" | "lg";
  density: "comfortable" | "compact" | "spacious";
  reduceMotion: boolean;
  landing: string;
  hour12: boolean;
  showSeconds: boolean;
  idleLogoutMinutes: number;
  desktopAlerts: boolean;
  alertSound: boolean;
  quietHours: boolean;
  quietStart: string;
  quietEnd: string;
  /** Critical alerts still come through during quiet hours. */
  quietLetCritical: boolean;
};

export type AccentName = "sage" | "blue" | "indigo" | "teal" | "amber" | "rose" | "slate";

export type PaletteName = "stone" | "ocean" | "graphite" | "sakura" | "forest";

export type BackdropKind = "style" | "gradient" | "glass" | "scenery" | "pattern";
export type BackdropName = "shanshui" | "ins" | "nature" | "aurora" | "dusk" | "frost" | "neon" | "mountains" | "waves" | "blueprint" | "topo";


/** Each backdrop's kind (styles/backdrops.css). Names and descriptions for
 * the settings page are in preferences-catalog.ts, outside the first load. */
export const backdrops: Record<BackdropName, { kind: BackdropKind }> = {
  shanshui: { kind: "style" },
  ins: { kind: "style" },
  nature: { kind: "style" },
  aurora: { kind: "gradient" },
  dusk: { kind: "gradient" },
  frost: { kind: "glass" },
  neon: { kind: "glass" },
  mountains: { kind: "scenery" },
  waves: { kind: "scenery" },
  blueprint: { kind: "pattern" },
  topo: { kind: "pattern" },
};

export type ThemeSet = "shanshui" | "ins" | "nature";

/** The photographs behind the theme sets (web/static/backdrops); their sets,
 * tones and names are in preferences-catalog.ts. */
export const backdropPhotoIds: ReadonlySet<string> = new Set("s1 s2 s3 s4 s5 s6 s7 s8 s9 s10 s11 s12 sd1 sd2 sd3 sd4 i1 i2 i3 i4 i5 i6 i7 i8 i9 i10 i11 i12 id1 id2 id3 id4 n1 n2 n3 n4 n5 n6 n7 n8 n9 nd1 nd2 nd3 nd4 nd5 nd6 nd7 nd8".split(" "));

/** Each set's own photographs, light and dark. */
export const setPhotos: Record<ThemeSet, [string, string]> = { shanshui: ["s5", "s7"], ins: ["i1", "id4"], nature: ["n5", "nd1"] };

const customPhoto = /^custom-([0-9a-f]{32})$/;

/** Where a photo preference's picture is; "" when there is none. Library
 * photos come from the panel (the client proxies them there too). */
export function photoURL(value: string, thumb = false): string {
  const custom = customPhoto.exec(value);
  if (custom) return `/backdrop-photos/${custom[1]}`;
  return backdropPhotoIds.has(value) ? `/static/backdrops/${value}${thumb ? ".thumb" : ""}.webp` : "";
}

/** The photographs shown for a theme set: the chosen ones or the set's own. */
export function photosFor(value: Pick<Preferences, "backdrop" | "photo" | "photoDark">): [string, string] | null {
  if (!value.backdrop || backdrops[value.backdrop].kind !== "style") return null;
  const own = setPhotos[value.backdrop as ThemeSet];
  return [value.photo || own[0], value.photoDark || own[1]];
}

export type AIAnswerStyle = "tinted" | "paper" | "outline" | "plain";

/** AI answer surfaces (index.css .ai-answer[data-ai-answer]). */
export const aiAnswerNames: readonly AIAnswerStyle[] = ["tinted", "paper", "outline", "plain"];

/** The panel themes (index.css :root[data-palette]). */
export const paletteNames: readonly PaletteName[] = ["stone", "ocean", "graphite", "sakura", "forest"];

const panelPaletteKey = "server-panel-panel-palette";

/** The administrator's default theme, remembered from the sign-in page and the session. */
export function panelPalette(): PaletteName {
  try {
    const value = window.localStorage.getItem(panelPaletteKey) as PaletteName | null;
    return value && (paletteNames as readonly string[]).includes(value) ? value : "stone";
  } catch {
    return "stone";
  }
}

export function setPanelPalette(value: string) {
  const next = ((paletteNames as readonly string[]).includes(value) ? value : "stone") as PaletteName;
  try {
    if (window.localStorage.getItem(panelPaletteKey) === next) return;
    window.localStorage.setItem(panelPaletteKey, next);
  } catch {
    return;
  }
  applyPreferences();
}

/** HSL triplets for --primary in light and dark mode (sage is the stylesheet default). */
export const accents: Record<AccentName, { light: string; dark: string }> = {
  sage: { light: "145 18% 42%", dark: "145 22% 58%" },
  blue: { light: "215 48% 48%", dark: "215 60% 68%" },
  indigo: { light: "237 46% 56%", dark: "237 62% 75%" },
  teal: { light: "185 48% 35%", dark: "184 36% 59%" },
  amber: { light: "35 60% 41%", dark: "36 60% 62%" },
  rose: { light: "348 38% 50%", dark: "349 58% 71%" },
  slate: { light: "214 13% 38%", dark: "214 14% 65%" },
};

export const defaultPreferences: Preferences = {
  palette: "",
  accent: "auto",
  backdrop: "",
  photo: "",
  photoDark: "",
  aiAnswer: "tinted",
  fontScale: "md",
  density: "comfortable",
  reduceMotion: false,
  landing: "",
  hour12: false,
  showSeconds: false,
  idleLogoutMinutes: 0,
  desktopAlerts: false,
  alertSound: false,
  quietHours: false,
  quietStart: "22:00",
  quietEnd: "07:00",
  quietLetCritical: true,
};

const storageKey = "server-panel-preferences";
const changeEvent = "server-panel:preferences";
const clock = /^([01]\d|2[0-3]):[0-5]\d$/;

export function loadPreferences(): Preferences {
  try {
    const stored = JSON.parse(window.localStorage.getItem(storageKey) || "{}") as Partial<Preferences>;
    const merged = { ...defaultPreferences, ...stored };
    // Before themes existed "sage" meant "no accent override".
    if (!("palette" in stored) && merged.accent === "sage") merged.accent = "auto";
    if (merged.accent !== "auto" && !(merged.accent in accents)) merged.accent = "auto";
    if (merged.palette && !(paletteNames as readonly string[]).includes(merged.palette)) merged.palette = "";
    if (merged.backdrop && !(merged.backdrop in backdrops)) merged.backdrop = "";
    if (typeof merged.photo !== "string" || (merged.photo && !photoURL(merged.photo))) merged.photo = "";
    if (typeof merged.photoDark !== "string" || (merged.photoDark && !photoURL(merged.photoDark))) merged.photoDark = "";
    if (!aiAnswerNames.includes(merged.aiAnswer)) merged.aiAnswer = "tinted";
    if (!["sm", "md", "lg"].includes(merged.fontScale)) merged.fontScale = "md";
    if (!["comfortable", "compact", "spacious"].includes(merged.density)) merged.density = "comfortable";
    merged.idleLogoutMinutes = Math.max(0, Math.min(1440, Math.round(Number(merged.idleLogoutMinutes) || 0)));
    if (!clock.test(merged.quietStart)) merged.quietStart = defaultPreferences.quietStart;
    if (!clock.test(merged.quietEnd)) merged.quietEnd = defaultPreferences.quietEnd;
    if (typeof merged.landing !== "string" || !/^\/?[a-z0-9-]*$/.test(merged.landing)) merged.landing = "";
    return merged;
  } catch {
    return { ...defaultPreferences };
  }
}

export function savePreferences(next: Preferences) {
  try {
    window.localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    /* Preference storage is optional (private windows). */
  }
  applyPreferences(next);
  window.dispatchEvent(new CustomEvent(changeEvent, { detail: next }));
}

/** The look the desktop client carries between panels (desktop/config.go Look). */
export type ClientLook = { palette?: string; backdrop?: string; aiAnswer?: string; photo?: string; photoDark?: string };

/** A photo uploaded to one panel does not exist on the others, so only
 * library photos travel. */
const travels = (photo: string) => (backdropPhotoIds.has(photo) ? photo : "");

export function lookOf(value: Preferences): ClientLook {
  return { palette: value.palette, backdrop: value.backdrop, aiAnswer: value.aiAnswer, photo: travels(value.photo), photoDark: travels(value.photoDark) };
}

/** Takes the client's look as this page's own, before the first paint; the
 * values are checked like any stored preference. */
export function adoptLook(look: ClientLook | undefined) {
  if (!look) return;
  const current = loadPreferences();
  // This panel's own uploaded photo stays unless the client brings another.
  const photo = (mine: string, theirs?: string) => (theirs ? travels(theirs) : customPhoto.test(mine) ? mine : "");
  const next = { ...current, palette: look.palette || "", backdrop: look.backdrop || "", aiAnswer: look.aiAnswer || "tinted", photo: photo(current.photo, look.photo), photoDark: photo(current.photoDark, look.photoDark) } as Preferences;
  if (next.palette === current.palette && next.backdrop === current.backdrop && next.aiAnswer === current.aiAnswer && next.photo === current.photo && next.photoDark === current.photoDark) return;
  try {
    window.localStorage.setItem(storageKey, JSON.stringify(next));
  } catch {
    /* Preference storage is optional (private windows). */
  }
  cached = null;
}

/** Pushes the visual preferences onto the document. */
export function applyPreferences(value: Preferences = loadPreferences()) {
  if (typeof document === "undefined") return;
  const root = document.documentElement;
  let style = document.getElementById("server-panel-preferences") as HTMLStyleElement | null;
  if (!style) {
    style = document.createElement("style");
    style.id = "server-panel-preferences";
    document.head.appendChild(style);
  }
  const palette = value.palette || panelPalette();
  if (palette === "stone") delete root.dataset.palette;
  else root.dataset.palette = palette;
  const backdrop = value.backdrop ? backdrops[value.backdrop] : undefined;
  if (backdrop) {
    root.dataset.backdrop = value.backdrop;
    root.dataset.backdropKind = backdrop.kind;
  } else {
    delete root.dataset.backdrop;
    delete root.dataset.backdropKind;
  }
  root.dataset.aiAnswer = value.aiAnswer;
  const rules: string[] = [];
  const photos = photosFor(value);
  if (photos) {
    rules.push(`:root{--bd-photo:url("${photoURL(photos[0])}")}`, `:root.dark{--bd-photo:url("${photoURL(photos[1])}")}`);
    root.dataset.photo = photos.join(" ");
  } else {
    delete root.dataset.photo;
  }
  if (value.accent !== "auto" && accents[value.accent]) {
    const accent = accents[value.accent];
    // Stronger than the theme blocks (:root[data-palette]).
    rules.push(`:root:root:root{--primary:${accent.light};--ring:${accent.light}}`, `:root.dark:root:root{--primary:${accent.dark};--ring:${accent.dark}}`);
  }
  style.textContent = rules.join("\n");
  root.style.fontSize = value.fontScale === "sm" ? "15px" : value.fontScale === "lg" ? "17.5px" : "";
  root.classList.toggle("density-compact", value.density === "compact");
  root.classList.toggle("density-spacious", value.density === "spacious");
  root.classList.toggle("reduce-motion", value.reduceMotion);
}

export function usePreferences(): [Preferences, (patch: Partial<Preferences>) => void] {
  const [value, setValue] = useState<Preferences>(() => loadPreferences());
  useEffect(() => {
    const onChange = (event: Event) => setValue((event as CustomEvent<Preferences>).detail || loadPreferences());
    const onStorage = (event: StorageEvent) => { if (event.key === storageKey) { const next = loadPreferences(); applyPreferences(next); setValue(next); } };
    window.addEventListener(changeEvent, onChange);
    window.addEventListener("storage", onStorage);
    return () => {
      window.removeEventListener(changeEvent, onChange);
      window.removeEventListener("storage", onStorage);
    };
  }, []);
  const update = (patch: Partial<Preferences>) => savePreferences({ ...loadPreferences(), ...patch });
  return [value, update];
}

/** True when "now" falls inside the quiet hours (which may wrap midnight). */
export function inQuietHours(value: Preferences, now = new Date()) {
  if (!value.quietHours) return false;
  const minutes = now.getHours() * 60 + now.getMinutes();
  const [sh, sm] = value.quietStart.split(":").map(Number);
  const [eh, em] = value.quietEnd.split(":").map(Number);
  const start = sh * 60 + sm;
  const end = eh * 60 + em;
  if (start === end) return false;
  return start < end ? minutes >= start && minutes < end : minutes >= start || minutes < end;
}

let cached: Preferences | null = null;
if (typeof window !== "undefined") {
  window.addEventListener(changeEvent, () => { cached = null; });
  window.addEventListener("storage", (event) => { if (event.key === storageKey) cached = null; });
}

/** Cached read for hot paths such as timestamp formatting. */
export function currentPreferences(): Preferences {
  if (!cached) cached = typeof window === "undefined" ? { ...defaultPreferences } : loadPreferences();
  return cached;
}
