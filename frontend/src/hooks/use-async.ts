import { useCallback, useEffect, useRef, useState } from "react";

export type AsyncStatus =
  "idle" | "loading" | "refreshing" | "success" | "empty" | "error";

export interface AsyncState<T> {
  data?: T;
  status: AsyncStatus;
  loading: boolean;
  refreshing: boolean;
  error?: Error;
}

export interface UseAsyncOptions<T> {
  enabled?: boolean;
  /** Set this only when the factory explicitly accepts an AbortSignal. */
  passSignal?: boolean;
  /** Shared key for in-flight request deduplication across hook instances. */
  dedupKey?: string;
  /**
   * Optional short-lived response cache for read-only data. A reload always
   * bypasses this cache; mutations should call the returned reload function.
   */
  cacheTtlMs?: number;
  /** Render a fresh cache value immediately while refreshing in the background. */
  staleWhileRevalidate?: boolean;
  /** Abort slow requests so a failed dependency can never remain pending. */
  timeoutMs?: number;
  /** Bounded retries for idempotent read requests. */
  retry?: number;
  retryDelayMs?: number;
  isEmpty?: (data: T) => boolean;
  /**
   * Polling or "refresh after an action" counter: a change refetches the same
   * query (bypassing the cache) while the current data stays on screen. Put it
   * here, not in the dependencies or dedupKey, or every poll blanks the view.
   */
  refresh?: unknown;
}

type Factory<T> = (() => Promise<T>) | ((signal: AbortSignal) => Promise<T>);

interface InFlightEntry<T> {
  promise: Promise<T>;
  // Where the entry is filed; it moves when the anonymous namespace is renamed.
  key?: string;
  subscribers: number;
  cancel: () => void;
  signal: AbortSignal;
}

// A deduplicated request can be observed by more than one page (for example,
// the header and the current page both load hosts). Keep the underlying
// request alive until the last observer leaves; otherwise unmounting the
// first observer aborts the shared promise for everyone else.
const inFlight = new Map<string, InFlightEntry<unknown>>();
const responseCache = new Map<string, { data: unknown; cachedAt: number }>();
let cacheNamespace = "anonymous";
// How long an expired read may still be shown (and refreshed in the
// background) when a query opts into stale-while-revalidate. Revisiting a
// page then renders at once instead of waiting for the network.
const staleMaxAgeMs = 5 * 60_000;

function staleState<T>(options: UseAsyncOptions<T>): AsyncState<T> | undefined {
  if (!options.staleWhileRevalidate || options.enabled === false) return undefined;
  const key = scopedKey(options.dedupKey);
  const cached = key ? responseCache.get(key) : undefined;
  if (!cached || Date.now() - cached.cachedAt > staleMaxAgeMs) return undefined;
  const empty = options.isEmpty?.(cached.data as T) === true;
  return { data: cached.data as T, status: empty ? "empty" : "success", loading: false, refreshing: false };
}

/** Session-scope shared reads so account switches cannot reuse host data. */
export function setAsyncCacheNamespace(namespace: string) {
  const next = namespace.trim() || "anonymous";
  if (next === cacheNamespace) return;
  if (cacheNamespace === "anonymous") {
    // The first page load reads before the session names the user, but with
    // that user's cookie: hand those reads over instead of discarding them,
    // or every first-screen request went out twice.
    const from = "anonymous:";
    for (const map of [inFlight, responseCache] as Map<string, unknown>[]) {
      for (const [key, value] of [...map]) {
        if (!key.startsWith(from)) continue;
        map.delete(key);
        const moved = `${next}:${key.slice(from.length)}`;
        map.set(moved, value);
        if (map === inFlight) (value as InFlightEntry<unknown>).key = moved;
      }
    }
    cacheNamespace = next;
    return;
  }
  cacheNamespace = next;
  for (const entry of inFlight.values()) entry.cancel();
  inFlight.clear();
  responseCache.clear();
  if (typeof window !== "undefined") {
    window.dispatchEvent(new CustomEvent("server-panel:async-cache-reset"));
  }
}

/** Invalidate cached V8 reads by key prefix without touching unrelated users. */
// In-flight requests invalidated while on their way (see onInvalidated).
const staleEntries = new WeakSet<object>();

export function invalidateAsyncCache(
  matcher?: string | ((key: string) => boolean),
) {
  const matches = (key: string) => {
    if (!matcher) return true;
    return typeof matcher === "function" ? matcher(key) : key.includes(matcher);
  };
  for (const key of responseCache.keys()) {
    if (matches(key)) responseCache.delete(key);
  }
  if (typeof window !== "undefined") {
    window.dispatchEvent(
      new CustomEvent("server-panel:async-cache-invalidated", {
        detail: { matcher },
      }),
    );
  }
}

/** The keys currently cached and in flight (for tests). */
export function asyncCacheKeysForTests() {
  return { cached: [...responseCache.keys()], inFlight: [...inFlight.keys()] };
}

/** Puts a response in the cache under the current namespace (for tests). */
export function cacheResponseForTests(key: string, data: unknown) {
  responseCache.set(scopedKey(key)!, { data, cachedAt: Date.now() });
}

function scopedKey(key?: string) {
  return key ? `${cacheNamespace}:${key}` : undefined;
}

export interface RequestGate {
  begin(): { token: number; signal: AbortSignal };
  cancel(): void;
  invalidate(): void;
  isCurrent(token: number): boolean;
}

/** Public request boundary used by hooks and race-condition tests. */
export function createRequestGate(): RequestGate {
  let token = 0;
  let controller: AbortController | undefined;
  return {
    begin() {
      controller?.abort();
      controller = new AbortController();
      token += 1;
      return { token, signal: controller.signal };
    },
    cancel() {
      controller?.abort();
      controller = undefined;
      token += 1;
    },
    invalidate() {
      controller = undefined;
      token += 1;
    },
    isCurrent(candidate) {
      return (
        candidate === token &&
        Boolean(controller) &&
        !controller?.signal.aborted
      );
    },
  };
}

function asError(error: unknown) {
  return error instanceof Error ? error : new Error(String(error));
}

function isAbort(error: unknown, signal: AbortSignal) {
  if (error instanceof Error && error.name === "TimeoutError") return false;
  return (
    signal.aborted ||
    (typeof DOMException !== "undefined" &&
      error instanceof DOMException &&
      error.name === "AbortError")
  );
}

function timeoutError(timeoutMs: number) {
  const error = new Error(`request timed out after ${timeoutMs}ms`);
  error.name = "TimeoutError";
  return error;
}

/** Rate limits are a real server response, not a transient transport error.
 * Retrying them from every mounted query creates a request storm and hides
 * the actionable retry guidance from the user.
 */
export function isRateLimitedError(error: unknown) {
  if (error && typeof error === "object") {
    const status = Number((error as { status?: unknown }).status);
    if (status === 429) return true;
  }
  const message = error instanceof Error ? error.message : String(error || "");
  return /\b429\b|rate\s*limit|too\s*many\s*requests/i.test(message);
}

function waitForRetry(delayMs: number, signal: AbortSignal) {
  if (delayMs <= 0) return Promise.resolve();
  return new Promise<void>((resolve, reject) => {
    let timer: number;
    const finish = () => {
      window.clearTimeout(timer);
      signal.removeEventListener("abort", abort);
    };
    const complete = () => {
      finish();
      resolve();
    };
    const abort = () => {
      finish();
      reject(new DOMException("The operation was aborted", "AbortError"));
    };
    timer = window.setTimeout(complete, delayMs);
    if (signal.aborted) return abort();
    signal.addEventListener("abort", abort, { once: true });
  });
}

/** Runs a factory with a timeout and bounded retries (exported for tests). */
export async function runBounded<T>(
  factory: Factory<T>,
  passSignal: boolean,
  signal: AbortSignal,
  cancel: () => void,
  timeoutMs: number,
  retries: number,
  retryDelayMs: number,
) {
  for (let attempt = 0; ; attempt += 1) {
    if (signal.aborted)
      throw new DOMException("The operation was aborted", "AbortError");
    let timer: number | undefined;
    try {
      const promise = passSignal
        ? (factory as (signal: AbortSignal) => Promise<T>)(signal)
        : (factory as () => Promise<T>)();
      const result =
        timeoutMs > 0
          ? await new Promise<T>((resolve, reject) => {
              timer = window.setTimeout(() => {
                reject(timeoutError(timeoutMs));
                // Abort the shared request after propagating a useful timeout
                // error to subscribers; this also interrupts SSH/HTTP fetches.
                cancel();
              }, timeoutMs);
              promise.then(resolve, reject);
            })
          : await promise;
      return result;
    } catch (error) {
      if (signal.aborted || attempt >= retries || isRateLimitedError(error)) throw error;
      await waitForRetry(retryDelayMs * Math.pow(2, attempt), signal);
    } finally {
      if (timer !== undefined) window.clearTimeout(timer);
    }
  }
}

export function useAsync<T>(
  factory: Factory<T>,
  dependencies: readonly unknown[],
  options: UseAsyncOptions<T> = {},
) {
  const enabled = options.enabled !== false;
  const [state, setState] = useState<AsyncState<T>>(() => staleState(options) ?? {
    status: enabled ? "loading" : "idle",
    loading: enabled,
    refreshing: false,
  });
  // Never label a previous host/range result as the new target, even for the
  // render before effects run. Same-target refreshes may retain their data.
  const identity = [cacheNamespace, options.dedupKey, ...dependencies];
  const previousIdentity = useRef(identity);
  if (identity.length !== previousIdentity.current.length || identity.some((value, index) => !Object.is(value, previousIdentity.current[index]))) {
    previousIdentity.current = identity;
    setState(staleState(options) ?? { status: enabled ? "loading" : "idle", loading: enabled, refreshing: false });
  }
  const [reloadToken, setReloadToken] = useState(0);
  const lastRefresh = useRef(options.refresh);
  const gateRef = useRef<RequestGate>();
  if (!gateRef.current) gateRef.current = createRequestGate();

  useEffect(() => {
    if (!enabled) {
      gateRef.current?.cancel();
      setState((current) => ({
        ...current,
        status: "idle",
        loading: false,
        refreshing: false,
        error: undefined,
      }));
      return;
    }
    const gate = gateRef.current!;
    const request = gate.begin();
    setState((current) => ({
      ...current,
      status: current.data === undefined ? "loading" : "refreshing",
      loading: current.data === undefined,
      refreshing: current.data !== undefined,
      error: undefined,
    }));

    const cacheTtlMs = Math.max(0, options.cacheTtlMs ?? 0);
    const dedupKey = scopedKey(options.dedupKey);
    const refreshed = !Object.is(lastRefresh.current, options.refresh);
    lastRefresh.current = options.refresh;
    if (dedupKey && cacheTtlMs > 0 && reloadToken === 0 && !refreshed) {
      const cached = responseCache.get(dedupKey);
      if (cached && Date.now() - cached.cachedAt <= cacheTtlMs) {
        const empty = options.isEmpty?.(cached.data as T) === true;
        setState({
          data: cached.data as T,
          status: empty ? "empty" : "success",
          loading: false,
          refreshing: false,
        });
        // A valid cache entry is already fresh for this query's TTL. Return it
        // without starting a second request on every remounted page; callers
        // can use reload/invalidateAsyncCache when an explicit refresh is
        // required. This keeps rapid navigation from creating a request storm.
        return () => gate.invalidate();
      }
      if (cached && options.staleWhileRevalidate && Date.now() - cached.cachedAt <= staleMaxAgeMs) {
        // Show the last answer straight away and refresh it below.
        const empty = options.isEmpty?.(cached.data as T) === true;
        setState({
          data: cached.data as T,
          status: empty ? "empty" : "success",
          loading: false,
          refreshing: true,
        });
      } else if (cached) responseCache.delete(dedupKey);
    }

    const existing = dedupKey
      ? (inFlight.get(dedupKey) as InFlightEntry<T> | undefined)
      : undefined;
    const entry: InFlightEntry<T> =
      existing ||
      (() => {
        const sharedController = new AbortController();
        // Generated V8 clients accept `{ signal }`, while a few legacy
        // factories accept the signal directly. Expose the same signal in
        // both shapes during the migration so cancellation remains real.
        try {
          Object.defineProperty(sharedController.signal, "signal", {
            configurable: true,
            value: sharedController.signal,
          });
        } catch {
          // Native AbortSignal implementations may be non-extensible; direct
          // signal factories still receive the original signal below.
        }
        const promise = runBounded(
          factory,
          Boolean(options.passSignal),
          sharedController.signal,
          () => sharedController.abort(),
          Math.max(0, options.timeoutMs ?? 0),
          Math.min(3, Math.max(0, options.retry ?? 0)),
          Math.max(0, options.retryDelayMs ?? 250),
        );
        const created: InFlightEntry<T> = {
          promise,
          subscribers: 0,
          signal: sharedController.signal,
          cancel: () => sharedController.abort(),
          key: dedupKey,
        };
        if (dedupKey) inFlight.set(dedupKey, created as InFlightEntry<unknown>);
        return created;
      })();
    entry.subscribers += 1;
    const promise = entry.promise;
    promise
      .then((data) => {
        if (entry.key && inFlight.get(entry.key) === entry)
          inFlight.delete(entry.key);
        if (!gate.isCurrent(request.token)) return;
        const stale = staleEntries.has(entry);
        const cacheKey = scopedKey(options.dedupKey);
        if (cacheKey && cacheTtlMs > 0 && !stale) {
          responseCache.set(cacheKey, { data, cachedAt: Date.now() });
        }
        if (stale) window.setTimeout(() => setReloadToken((value) => value + 1), 0);
        const empty = options.isEmpty?.(data) === true;
        setState({
          data,
          status: empty ? "empty" : "success",
          loading: false,
          refreshing: false,
        });
      })
      .catch((error: unknown) => {
        if (entry.key && inFlight.get(entry.key) === entry)
          inFlight.delete(entry.key);
        if (!gate.isCurrent(request.token) || isAbort(error, entry.signal))
          return;
        setState((current) => readFailureState(current, asError(error)));
      });
    return () => {
      gate.invalidate();
      entry.subscribers = Math.max(0, entry.subscribers - 1);
      if (entry.subscribers === 0) {
        entry.cancel();
        if (entry.key && inFlight.get(entry.key) === entry)
          inFlight.delete(entry.key);
      }
    };
    // The factory is intentionally supplied by the page seam; dependencies describe its inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    ...dependencies,
    reloadToken,
    options.refresh,
    enabled,
    options.passSignal,
    options.dedupKey,
    options.cacheTtlMs,
    options.staleWhileRevalidate,
    options.timeoutMs,
    options.retry,
    options.retryDelayMs,
  ]);

  useEffect(() => {
    if (typeof window === "undefined") return;
    const reset = () => {
      gateRef.current?.cancel();
      setState((current) => ({
        ...current,
        data: undefined,
        status: enabled ? "loading" : "idle",
        loading: enabled,
        refreshing: false,
        error: undefined,
      }));
      // A cache namespace change cancels shared in-flight requests. Start a
      // fresh request for mounted consumers so a cancelled request cannot
      // leave a visible page in an endless loading state.
      setReloadToken((value) => value + 1);
    };
    window.addEventListener("server-panel:async-cache-reset", reset);
    return () =>
      window.removeEventListener("server-panel:async-cache-reset", reset);
  }, [enabled]);

  useEffect(() => {
    if (typeof window === "undefined" || !options.dedupKey) return;
    const onInvalidated = (event: Event) => {
      const matcher = (
        event as CustomEvent<{ matcher?: string | ((key: string) => boolean) }>
      ).detail?.matcher;
      const key = scopedKey(options.dedupKey);
      if (
        !key ||
        (typeof matcher === "string" && !key.includes(matcher)) ||
        (typeof matcher === "function" && !matcher(key))
      )
        return;
      responseCache.delete(key);
      // A request for this key is already on its way. Restarting it would
      // abort it (a burst of invalidations kept such queries from ever
      // completing), but it may have been answered before the change that
      // invalidated it: it finishes, and is then asked once more.
      const pending = inFlight.get(key);
      if (pending) {
        staleEntries.add(pending);
        return;
      }
      setReloadToken((value) => value + 1);
    };
    window.addEventListener(
      "server-panel:async-cache-invalidated",
      onInvalidated,
    );
    return () =>
      window.removeEventListener(
        "server-panel:async-cache-invalidated",
        onInvalidated,
      );
  }, [options.dedupKey]);

  const reload = useCallback(() => setReloadToken((value) => value + 1), []);
  return { ...state, reload };
}

/** A failed refresh must not discard a valid result for the same identity.
 * Namespace/host changes reset state separately before starting the read. */
export function readFailureState<T>(current: AsyncState<T>, error: Error): AsyncState<T> {
 return { ...current, status: current.data === undefined ? "error" : "success", loading:false, refreshing:false, error };
}
