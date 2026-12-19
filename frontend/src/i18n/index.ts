import { createContext, createElement, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import type { ZhCN } from "./zh-CN";
import { loadServerMessages } from "@/errors/server-message-lookup";

export type Language = "zh-CN" | "en-US";
export type DeepString<T> = T extends string ? string : { [K in keyof T]: DeepString<T[K]> };
export type TranslationTree = DeepString<ZhCN>;
export type TranslationKey = string;

export const LANGUAGE_MANIFEST = Object.freeze({
  name: "frontend-language-manifest",
  version: "1.0.0",
  defaultLanguage: "zh-CN" as Language,
  supportedLanguages: ["zh-CN", "en-US"] as Language[],
});

// Each language's dictionary is its own chunk, fetched before the first paint
// (main.tsx awaits loadLanguage) or when the reader switches: neither ships in
// the entry script, and a reader downloads only the language they read
// (~80 KB each). Chinese is still the fallback for a key English lacks once
// it has been loaded.
const translations: Partial<Record<Language, TranslationTree>> = {};
const loadingDictionary: Partial<Record<Language, Promise<void>>> = {};

function loadDictionary(language: Language): Promise<void> {
  if (translations[language]) return Promise.resolve();
  const load = () =>
    language === "en-US"
      ? import("./en-US").then((module) => { translations["en-US"] = module.enUS; })
      : import("./zh-CN").then((module) => { translations["zh-CN"] = module.zhCN; });
  // One retry: a dictionary that fails to load leaves the panel showing keys.
  loadingDictionary[language] ??= load().catch(load).catch((error: unknown) => {
    delete loadingDictionary[language];
    throw error;
  });
  return loadingDictionary[language]!;
}

// A page's own copy (src/i18n/pages/*.ts) loads with the page, not with the
// first bundle: both languages of one page are small, and the main
// dictionary would otherwise grow with every module.
const pageTranslations: Record<Language, Record<string, unknown>> = { "zh-CN": {}, "en-US": {} };

/** Registers a page dictionary under namespace; English must have the same keys as Chinese. */
export function definePageMessages<T extends object>(namespace: string, zh: T, en: DeepString<T>) {
  pageTranslations["zh-CN"][namespace] = zh;
  pageTranslations["en-US"][namespace] = en;
}

export async function loadLanguage(language: Language) {
  if (language !== "en-US") return loadDictionary("zh-CN");
  await loadDictionary("en-US");
  // Warm server-side error translations in the background so en-US first paint
  // does not block on the ~137 KB server-messages chunk.
  void loadServerMessages().catch(() => undefined);
}

export function storedLanguage(): Language {
  try {
    const stored = window.localStorage.getItem("server-panel-language") as Language | null;
    return stored && LANGUAGE_MANIFEST.supportedLanguages.includes(stored) ? stored : LANGUAGE_MANIFEST.defaultLanguage;
  } catch {
    return LANGUAGE_MANIFEST.defaultLanguage;
  }
}
const I18nContext = createContext<I18nContextValue | null>(null);

interface I18nContextValue {
  language: Language;
  setLanguage: (language: Language) => void;
  t: (key: TranslationKey, values?: Record<string, string | number>) => string;
  /** Inline bilingual text: picks the variant for the active language. */
  tx: (zh: string, en: string, values?: Record<string, string | number>) => string;
}

function readPath(tree: object | undefined, key: string): unknown {
  return key.split(".").reduce<unknown>((value, part) => (value && typeof value === "object" ? (value as Record<string, unknown>)[part] : undefined), tree);
}

function interpolate(value: string, values?: Record<string, string | number>) {
  return value.replace(/\{(\w+)\}/g, (_, key: string) => String(values?.[key] ?? `{${key}}`));
}

export function createTranslator(language: Language = LANGUAGE_MANIFEST.defaultLanguage) {
  return (key: TranslationKey, values?: Record<string, string | number>) => {
    const fallback = LANGUAGE_MANIFEST.defaultLanguage;
    const value = readPath(translations[language], key) ?? readPath(pageTranslations[language], key) ?? readPath(translations[fallback], key) ?? readPath(pageTranslations[fallback], key) ?? key;
    return interpolate(typeof value === "string" ? value : key, values);
  };
}

export function createInlineTranslator(language: Language = LANGUAGE_MANIFEST.defaultLanguage) {
  return (zh: string, en: string, values?: Record<string, string | number>) => interpolate(language === "en-US" ? en : zh, values);
}

let activeLanguage: Language = LANGUAGE_MANIFEST.defaultLanguage;

/** Inline bilingual text outside the hook (helpers, thrown errors). Follows the provider's language; components re-render on change because they consume the context. */
export function localize(zh: string, en: string, values?: Record<string, string | number>) {
  return createInlineTranslator(activeLanguage)(zh, en, values);
}

/** A page-dictionary key outside the hook (helpers, thrown errors), in the active language. */
export function translate(key: TranslationKey, values?: Record<string, string | number>) {
  return createTranslator(activeLanguage)(key, values);
}

/** One language of a pair that is data, not interface copy (a stored
 * "中文 / English" name, a server message and its translation); unlike
 * localize it fills in no {placeholders}. */
export function pickLanguage(zh: string, en: string) {
  return activeLanguage === "en-US" ? en : zh;
}

/** What joins items of a list in the active language: "、" or ", " (U-04). */
export function listSep() {
  return activeLanguage === "en-US" ? ", " : "、";
}

export function I18nProvider({ children }: { children: ReactNode }) {
  const [language, setLanguage] = useState<Language>(storedLanguage);
  // main.tsx preloads the saved language; this covers any other entry point.
  const [loaded, setLoaded] = useState(() => Boolean(translations[language]));
  useEffect(() => {
    if (!loaded) void loadLanguage(language).then(() => setLoaded(true));
  }, [language, loaded]);
  activeLanguage = language;
  const value = useMemo<I18nContextValue>(() => ({ language, setLanguage: (next) => { void loadLanguage(next).then(() => { setLanguage(next); try { window.localStorage.setItem("server-panel-language", next); } catch { /* ignore storage errors */ } }).catch(() => undefined); }, t: createTranslator(language), tx: createInlineTranslator(language) }), [language, loaded]);
  return createElement(I18nContext.Provider, { value }, children);
}

export function useI18n() {
  const value = useContext(I18nContext);
  if (!value) throw new Error("useI18n must be used inside I18nProvider");
  return value;
}

export type Translator = ReturnType<typeof createTranslator>;
