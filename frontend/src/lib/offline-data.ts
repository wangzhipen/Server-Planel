// Pages showing the desktop client's offline copy (plan C7): the gateway
// answers a read it cannot pass on with the last answer it kept, marked with
// when it was read. The oldest such time is shown in the offline banner, and
// once the panel is back every page reads again.

export const CACHED_AT_HEADER = "X-Gateway-Cached-At";

let oldest: number | undefined;
const listeners = new Set<() => void>();

/** Notes a response that came from the offline copy. */
export function noteOfflineAnswer(headers: Pick<Headers, "get">) {
  const value = headers.get(CACHED_AT_HEADER);
  if (!value) return;
  const at = Date.parse(value);
  if (!Number.isFinite(at) || (oldest !== undefined && oldest <= at)) return;
  oldest = at;
  listeners.forEach((listener) => listener());
}

/** When the oldest answer shown from the offline copy was read, if any is shown. */
export function offlineDataSince() {
  return oldest;
}

/** Forgets the offline answers once pages have read again; true when there were any. */
export function clearOfflineAnswers() {
  if (oldest === undefined) return false;
  oldest = undefined;
  listeners.forEach((listener) => listener());
  return true;
}

export function subscribeOfflineAnswers(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}
