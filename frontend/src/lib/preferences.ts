import { useEffect, useState } from "react";

/**
 * Per-browser interface preferences (Settings → General / Appearance /
 * Notifications / Security). Like the theme and language they live in this
 * browser only; every value takes effect at once.
 */
export type Preferences = {
  accent: AccentName;
  fontScale: "sm" | "md" | "lg";
  density: "comfortable" | "compact";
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
};

export type AccentName = "sage" | "blue" | "indigo" | "teal" | "amber" | "rose" | "slate";

/** HSL triplets for --primary in light and dark mode (sage is the stylesheet default). */
export const accents: Record<AccentName, { label: [string, string]; light: string; dark: string; swatch: string }> = {
  sage: { label: ["鼠尾草绿", "Sage"], light: "145 18% 42%", dark: "145 22% 58%", swatch: "#5b7f6a" },
  blue: { label: ["湖蓝", "Blue"], light: "215 48% 48%", dark: "215 60% 68%", swatch: "#3f6fb5" },
  indigo: { label: ["靛紫", "Indigo"], light: "237 46% 56%", dark: "237 62% 75%", swatch: "#5a5fc4" },
  teal: { label: ["青碧", "Teal"], light: "185 48% 35%", dark: "184 36% 59%", swatch: "#2f7f86" },
  amber: { label: ["琥珀", "Amber"], light: "35 60% 41%", dark: "36 60% 62%", swatch: "#a8742a" },
  rose: { label: ["蔷薇", "Rose"], light: "348 38% 50%", dark: "349 58% 71%", swatch: "#b04f63" },
  slate: { label: ["石墨", "Slate"], light: "214 13% 38%", dark: "214 14% 65%", swatch: "#55606e" },
};

export const defaultPreferences: Preferences = {
  accent: "sage",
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
};

const storageKey = "server-panel-preferences";
const changeEvent = "server-panel:preferences";
const clock = /^([01]\d|2[0-3]):[0-5]\d$/;

export function loadPreferences(): Preferences {
  try {
    const stored = JSON.parse(window.localStorage.getItem(storageKey) || "{}") as Partial<Preferences>;
    const merged = { ...defaultPreferences, ...stored };
    if (!(merged.accent in accents)) merged.accent = "sage";
    if (!["sm", "md", "lg"].includes(merged.fontScale)) merged.fontScale = "md";
    if (!["comfortable", "compact"].includes(merged.density)) merged.density = "comfortable";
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
  const accent = accents[value.accent] || accents.sage;
  const rules: string[] = [];
  if (value.accent !== "sage") {
    rules.push(`:root{--primary:${accent.light};--ring:${accent.light}}`, `:root.dark{--primary:${accent.dark};--ring:${accent.dark}}`);
  }
  style.textContent = rules.join("\n");
  root.style.fontSize = value.fontScale === "sm" ? "15px" : value.fontScale === "lg" ? "17.5px" : "";
  root.classList.toggle("density-compact", value.density === "compact");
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
