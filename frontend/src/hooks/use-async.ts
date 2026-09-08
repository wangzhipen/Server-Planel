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
  isEmpty?: (data: T) => boolean;
}

type Factory<T> = (() => Promise<T>) | ((signal: AbortSignal) => Promise<T>);

interface InFlightEntry<T> {
  promise: Promise<T>;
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

/** Session-scope shared reads so account switches cannot reuse host data. */
export function setAsyncCacheNamespace(namespace: string) {
  const next = namespace.trim() || "anonymous";
  if (next === cacheNamespace) return;
  cacheNamespace = next;
  for (const entry of inFlight.values()) entry.cancel();
  inFlight.clear();
  responseCache.clear();
  if (typeof window !== "undefined") {
    window.dispatchEvent(new CustomEvent("server-panel:async-cache-reset"));
  }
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
  return (
    signal.aborted ||
    (typeof DOMException !== "undefined" &&
      error instanceof DOMException &&
      error.name === "AbortError")
  );
}

export function useAsync<T>(
  factory: Factory<T>,
  dependencies: readonly unknown[],
  options: UseAsyncOptions<T> = {},
) {
  const enabled = options.enabled !== false;
  const [state, setState] = useState<AsyncState<T>>({
    status: enabled ? "loading" : "idle",
    loading: enabled,
    refreshing: false,
  });
  const [reloadToken, setReloadToken] = useState(0);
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
    if (dedupKey && cacheTtlMs > 0 && reloadToken === 0) {
      const cached = responseCache.get(dedupKey);
      if (cached && Date.now() - cached.cachedAt <= cacheTtlMs) {
        const empty = options.isEmpty?.(cached.data as T) === true;
        setState({
          data: cached.data as T,
          status: empty ? "empty" : "success",
          loading: false,
          refreshing: false,
        });
        return () => gate.invalidate();
      }
      if (cached) responseCache.delete(dedupKey);
    }

    const existing = dedupKey
      ? (inFlight.get(dedupKey) as InFlightEntry<T> | undefined)
      : undefined;
    const entry: InFlightEntry<T> =
      existing ||
      (() => {
        const sharedController = new AbortController();
        const promise = options.passSignal
          ? (factory as (signal: AbortSignal) => Promise<T>)(
              sharedController.signal,
            )
          : (factory as () => Promise<T>)();
        const created: InFlightEntry<T> = {
          promise,
          subscribers: 0,
          signal: sharedController.signal,
          cancel: () => sharedController.abort(),
        };
        if (dedupKey)
          inFlight.set(dedupKey, created as InFlightEntry<unknown>);
        return created;
      })();
    entry.subscribers += 1;
    const promise = entry.promise;
    promise
      .then((data) => {
        if (dedupKey && inFlight.get(dedupKey) === entry)
          inFlight.delete(dedupKey);
        if (!gate.isCurrent(request.token)) return;
        if (dedupKey && cacheTtlMs > 0) {
          responseCache.set(dedupKey, { data, cachedAt: Date.now() });
        }
        const empty = options.isEmpty?.(data) === true;
        setState({
          data,
          status: empty ? "empty" : "success",
          loading: false,
          refreshing: false,
        });
      })
      .catch((error: unknown) => {
        if (dedupKey && inFlight.get(dedupKey) === entry)
          inFlight.delete(dedupKey);
        if (!gate.isCurrent(request.token) || isAbort(error, entry.signal))
          return;
        setState({
          status: "error",
          loading: false,
          refreshing: false,
          error: asError(error),
        });
      });
    return () => {
      gate.invalidate();
      entry.subscribers = Math.max(0, entry.subscribers - 1);
      if (entry.subscribers === 0) {
        entry.cancel();
        if (dedupKey && inFlight.get(dedupKey) === entry)
          inFlight.delete(dedupKey);
      }
    };
    // The factory is intentionally supplied by the page seam; dependencies describe its inputs.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    ...dependencies,
    reloadToken,
    enabled,
    options.passSignal,
    options.dedupKey,
    options.cacheTtlMs,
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
    return () => window.removeEventListener("server-panel:async-cache-reset", reset);
  }, [enabled]);

  const reload = useCallback(() => setReloadToken((value) => value + 1), []);
  return { ...state, reload };
}
