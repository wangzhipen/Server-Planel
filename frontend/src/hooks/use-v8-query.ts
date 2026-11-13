import { useCallback, useEffect, useRef, useState } from "react";

import { useAsync, type AsyncState, type UseAsyncOptions } from "./use-async";
import { useWorkbenchVisible } from "@/layouts/workbench-context";

export { invalidateAsyncCache, setAsyncCacheNamespace } from "./use-async";

type V8Factory<T> = (() => Promise<T>) | ((signal: AbortSignal) => Promise<T>);

type V8QueryOptions<T> = UseAsyncOptions<T> & {
  /** When true, a cached value is rendered while the request refreshes. */
  staleWhileRevalidate?: boolean;
};

/**
 * Shared V8 read seam. The canonical form is `(key, factory, deps, options)`.
 * The compatibility overload keeps existing pages source-compatible while
 * they migrate; both forms still execute through the same V8 request gate.
 */
export function useV8Query<T>(
  key: string,
  factory: (signal: AbortSignal) => Promise<T>,
  dependencies?: readonly unknown[],
  options?: V8QueryOptions<T>,
): AsyncState<T> & { reload: () => void };
export function useV8Query<T>(
  factory: V8Factory<T>,
  dependencies?: readonly unknown[],
  options?: V8QueryOptions<T>,
): AsyncState<T> & { reload: () => void };
export function useV8Query<T>(
  keyOrFactory: string | V8Factory<T>,
  factoryOrDependencies: V8Factory<T> | readonly unknown[] = [],
  dependenciesOrOptions: readonly unknown[] | V8QueryOptions<T> = [],
  canonicalOptions: V8QueryOptions<T> = {},
): AsyncState<T> & { reload: () => void } {
  const workbenchVisible = useWorkbenchVisible();
  const canonical = typeof keyOrFactory === "string";
  const legacyOptions = canonical
    ? undefined
    : (dependenciesOrOptions as V8QueryOptions<T>);
  const key = canonical ? keyOrFactory : legacyOptions?.dedupKey;
  const factory = (
    canonical ? factoryOrDependencies : keyOrFactory
  ) as V8Factory<T>;
  const dependencies = (
    canonical ? dependenciesOrOptions : factoryOrDependencies
  ) as readonly unknown[];
  const options = (
    canonical ? canonicalOptions : dependenciesOrOptions
  ) as V8QueryOptions<T>;
  return useAsync(factory, dependencies, {
    ...options,
    enabled: options.enabled !== false && workbenchVisible,
    passSignal: true,
    dedupKey: key,
    cacheTtlMs: options.cacheTtlMs ?? 2_000,
    staleWhileRevalidate: options.staleWhileRevalidate ?? true,
    timeoutMs: options.timeoutMs ?? defaultTimeoutMs(key),
    retry: options.retry ?? 1,
  });
}

function defaultTimeoutMs(key?: string) {
  const value = (key || "").toLowerCase();
  // Capability and workspace reads probe the host over SSH when it is in
  // direct mode (2-4s on a cold connection). A shorter budget aborted them and
  // made supported sections report "capability not declared" at random.
  if (/(capabilit|workspace)/.test(value)) return 12_000;
  // The market probes the host (Docker, network reachability of every
  // download source) and lists its installs; both take several seconds.
  if (value.startsWith("market-")) return 30_000;
  // A cluster or host behind a remote Agent answers each read a round trip
  // later (a second or more over a slow link), and the security reads run a
  // script on the host: 10 seconds aborted them and the retry started over,
  // so pages such as the monitoring preflight never loaded.
  if (value.startsWith("k8s-") || value.startsWith("security-")) return 45_000;
  // Storage runs lsblk and df on the host, which the server allows 45 seconds
  // (a slow Agent link or a network mount makes df slow); waiting only 10
  // seconds left the page failing on such hosts.
  if (value.startsWith("storage:")) return 50_000;
  if (value.startsWith("services-list") || value.startsWith("software-installed")) return 25_000;
  if (/(runtime|permission|catalog|compatibility|hosts-list)/.test(value))
    return 4_000;
  return 10_000;
}

export function useHostQuery<T>(
  hostId: string | undefined,
  key: string,
  factory: (hostId: string, signal: AbortSignal) => Promise<T>,
  dependencies: readonly unknown[] = [],
  options: Omit<UseAsyncOptions<T>, "dedupKey" | "passSignal" | "enabled"> = {},
) {
  return useV8Query(
    `${key}:${hostId || "none"}`,
    (signal) => factory(hostId!, signal),
    [hostId, ...dependencies],
    { ...options, enabled: Boolean(hostId) },
  );
}

export interface V8MutationState<T> {
  data?: T;
  status: "idle" | "running" | "success" | "error";
  error?: Error;
}

/** Mutation seam with cancellation and stale-result protection. */
export function useV8Mutation<Input, Output>(
  factory: (input: Input, signal: AbortSignal) => Promise<Output>,
) {
  const controller = useRef<AbortController>();
  const [state, setState] = useState<V8MutationState<Output>>({
    status: "idle",
  });
  useEffect(() => () => controller.current?.abort(), []);
  const mutate = useCallback(
    async (input: Input) => {
      controller.current?.abort();
      const current = new AbortController();
      controller.current = current;
      setState({ status: "running" });
      try {
        const data = await factory(input, current.signal);
        if (!current.signal.aborted && controller.current === current)
          setState({ status: "success", data });
        return data;
      } catch (error) {
        if (current.signal.aborted || controller.current !== current)
          throw error;
        const normalized =
          error instanceof Error ? error : new Error(String(error));
        setState({ status: "error", error: normalized });
        throw normalized;
      }
    },
    [factory],
  );
  const cancel = useCallback(() => controller.current?.abort(), []);
  return { ...state, mutate, cancel };
}
