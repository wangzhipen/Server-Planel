import { afterEach, describe, expect, it, vi } from "vitest";
import { eventRefreshScheduler, type RefreshClock } from "./event-refresh-scheduler";
afterEach(() => vi.useRealTimers());
describe("event refresh lifecycle", () => {
 it("bounds progress bursts even when refresh replaces the subscription", () => {
  vi.useFakeTimers(); vi.setSystemTime(0);
  const clock: RefreshClock = { lastPoll: undefined }; const refresh = vi.fn();
  let scheduler = eventRefreshScheduler(clock, 3000, refresh);
  scheduler.notify(); expect(refresh).toHaveBeenCalledTimes(1);
  scheduler.dispose(); scheduler = eventRefreshScheduler(clock, 3000, refresh);
  for (let i = 0; i < 20; i++) scheduler.notify();
  vi.advanceTimersByTime(2999); expect(refresh).toHaveBeenCalledTimes(1);
  vi.advanceTimersByTime(1); expect(refresh).toHaveBeenCalledTimes(2);
  scheduler.notify(); scheduler.notify(true); expect(refresh).toHaveBeenCalledTimes(3);
  vi.advanceTimersByTime(3000); expect(refresh).toHaveBeenCalledTimes(3);
  scheduler.dispose();
 });
 it("releases pending work on unmount and ignores stale events", () => {
  vi.useFakeTimers(); const refresh = vi.fn();
  const scheduler = eventRefreshScheduler({lastPoll: Date.now()}, 3000, refresh);
  scheduler.notify(); scheduler.dispose(); scheduler.notify(true);
  vi.advanceTimersByTime(3000); expect(refresh).not.toHaveBeenCalled();
 });
});
