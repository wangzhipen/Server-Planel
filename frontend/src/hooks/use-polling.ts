import { useEffect, useRef } from "react";

/**
 * Calls tick every interval, skipping a tick while the previous one is still
 * running, until the returned function stops it.
 */
export function startPolling(tick: () => Promise<unknown> | void, interval = 3000) {
  let busy = false;
  const timer = setInterval(() => {
    if (busy) return;
    busy = true;
    void Promise.resolve()
      .then(tick)
      .catch(() => undefined)
      .finally(() => { busy = false; });
  }, interval);
  return () => clearInterval(timer);
}

/**
 * startPolling while active; it stops when inactive or unmounted. Following
 * logs re-reads their tail this way (r391 optimisation 10).
 */
export function usePolling(tick: () => Promise<unknown> | void, active: boolean, interval = 3000) {
  const latest = useRef(tick);
  latest.current = tick;
  useEffect(() => (active ? startPolling(() => latest.current(), interval) : undefined), [active, interval]);
}
