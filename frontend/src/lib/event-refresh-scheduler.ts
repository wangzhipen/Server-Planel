export interface RefreshClock { lastPoll: number | undefined }
// Share the clock across subscription replacement; dispose only owns its timer.
export function eventRefreshScheduler(clock: RefreshClock, intervalMs: number, refresh: () => void) {
  let pending: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  const poll = () => { pending = undefined; if (disposed) return; clock.lastPoll = Date.now(); refresh(); };
  return {
    notify(terminal = false) {
      if (disposed) return;
      const elapsed = clock.lastPoll === undefined ? intervalMs : Date.now() - clock.lastPoll;
      if (terminal || elapsed >= intervalMs) { if (pending !== undefined) clearTimeout(pending); poll(); }
      else if (pending === undefined) pending = setTimeout(poll, intervalMs - elapsed);
    },
    dispose() { disposed = true; if (pending !== undefined) clearTimeout(pending); pending = undefined; },
  };
}
