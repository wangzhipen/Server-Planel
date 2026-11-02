import { useCallback, useState, type Dispatch, type SetStateAction } from "react";
import { isDesktop } from "@/lib/desktop";

const PREFIX = "sp.desktop.remembered.";

export function readRemembered<T>(name: string, fallback: T): T {
  if (!name || !isDesktop()) return fallback;
  try {
    const raw = window.localStorage.getItem(PREFIX + name);
    if (raw === null) return fallback;
    const value = JSON.parse(raw) as unknown;
    // An older version may have kept something else under this name.
    return typeof value === typeof fallback ? (value as T) : fallback;
  } catch {
    return fallback;
  }
}

export function writeRemembered(name: string, value: unknown) {
  if (!name || !isDesktop()) return;
  try {
    window.localStorage.setItem(PREFIX + name, JSON.stringify(value));
  } catch {
    /* Storage is full or blocked; the page still works, it just won't remember. */
  }
}

/**
 * useState that the client remembers across closing a tab and restarting: filters
 * and the like. In a browser it is plain useState. An empty name remembers nothing.
 */
export function useRemembered<T>(name: string, initial: T): [T, Dispatch<SetStateAction<T>>] {
  const [value, setValue] = useState<T>(() => readRemembered(name, initial));
  const set = useCallback<Dispatch<SetStateAction<T>>>((next) => {
    setValue((current) => {
      const resolved = typeof next === "function" ? (next as (current: T) => T)(current) : next;
      writeRemembered(name, resolved);
      return resolved;
    });
  }, [name]);
  return [value, set];
}
