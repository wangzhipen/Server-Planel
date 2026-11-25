import { lazy, type ComponentType } from "react";

// Page chunks keep stable file names (see vite.config.ts), so after a panel
// upgrade a tab that is still running the old bundle would lazy-load the
// new chunk and break on mismatched exports ("x is not a function"). The
// frontend manifest hash read when the app started is the baseline: once
// the served one differs, the next page load reloads the whole app instead.

const MANIFEST = "/static/react/frontend-manifest.json";
const RELOAD_KEY = "server-panel:stale-reload-at";

let baseline: string | undefined;
let stale = false;
let checkedAt = 0;

async function servedHash(): Promise<string | undefined> {
  try {
    const response = await fetch(MANIFEST, { cache: "no-store", credentials: "include", headers: { Accept: "application/json" } });
    if (!response.ok) return undefined;
    const manifest = (await response.json()) as { frontendHash?: string; assetHash?: string };
    return manifest.frontendHash || manifest.assetHash;
  } catch {
    return undefined;
  }
}

if (typeof window !== "undefined") {
  void servedHash().then((hash) => {
    baseline ??= hash;
  });
}

/** Whether the panel now serves a different frontend than this tab runs. */
export async function bundleIsStale(force = false): Promise<boolean> {
  if (stale) return true;
  if (!force && Date.now() - checkedAt < 30_000) return false;
  checkedAt = Date.now();
  const hash = await servedHash();
  if (!hash) return false;
  if (!baseline) {
    baseline = hash;
    return false;
  }
  stale = hash !== baseline;
  return stale;
}

/** Reloads once a minute at most, so a broken release cannot loop. */
export function reloadForNewVersion(): boolean {
  try {
    const last = Number(window.sessionStorage.getItem(RELOAD_KEY) || 0);
    if (Date.now() - last < 60_000) return false;
    window.sessionStorage.setItem(RELOAD_KEY, String(Date.now()));
  } catch {
    // Without storage, still reload: a stale bundle is worse than one reload.
  }
  window.location.reload();
  return true;
}

const never = () => new Promise<never>(() => undefined);

/** React.lazy that reloads the app instead of mixing two releases. Its
 * `preload` fetches the page's code ahead of a click (a pointer resting on the
 * sidebar, or idle time), so opening it shows the page at once instead of a
 * loading line first. A failed preload is forgotten; the click then loads it
 * the usual way. */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function lazyPage<T extends ComponentType<any>>(loader: () => Promise<{ default: T }>) {
  let preloaded: Promise<{ default: T }> | null = null;
  const component = lazy(async () => {
    if (preloaded) {
      try {
        return await preloaded;
      } catch {
        /* Load it the usual way below. */
      }
    }
    if ((await bundleIsStale()) && reloadForNewVersion()) return never();
    try {
      return await loader();
    } catch (error) {
      if ((await bundleIsStale(true)) && reloadForNewVersion()) return never();
      throw error;
    }
  });
  return Object.assign(component, {
    preload() {
      if (preloaded) return;
      preloaded = loader();
      preloaded.catch(() => { preloaded = null; });
    },
  });
}

/** lazyPage for a module's named export: lazyNamed(() => import("./x"), "XPage"). */
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export function lazyNamed<M extends Record<K, ComponentType<any>>, K extends keyof M & string>(loader: () => Promise<M>, name: K) {
  return lazyPage(() => loader().then((module) => ({ default: module[name] })));
}
