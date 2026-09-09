import { useCallback, useEffect, useRef, useState } from "react";

import { useAsync, type AsyncState, type UseAsyncOptions } from "./use-async";

/** Shared V8 read seam. Pages provide a generated-client factory only. */
export function useV8Query<T>(
  key: string,
  factory: (signal: AbortSignal) => Promise<T>,
  dependencies: readonly unknown[] = [],
  options: Omit<UseAsyncOptions<T>, "dedupKey" | "passSignal"> = {},
): AsyncState<T> & { reload: () => void } {
  return useAsync(factory, dependencies, {
    ...options,
    passSignal: true,
    dedupKey: key,
  });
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
  const [state, setState] = useState<V8MutationState<Output>>({ status: "idle" });
  useEffect(() => () => controller.current?.abort(), []);
  const mutate = useCallback(async (input: Input) => {
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    setState({ status: "running" });
    try {
      const data = await factory(input, current.signal);
      if (!current.signal.aborted && controller.current === current) setState({ status: "success", data });
      return data;
    } catch (error) {
      if (current.signal.aborted || controller.current !== current) throw error;
      const normalized = error instanceof Error ? error : new Error(String(error));
      setState({ status: "error", error: normalized });
      throw normalized;
    }
  }, [factory]);
  const cancel = useCallback(() => controller.current?.abort(), []);
  return { ...state, mutate, cancel };
}
