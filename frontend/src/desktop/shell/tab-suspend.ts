// Background tabs give their memory back (plan C8): a tab out of sight for
// longer than SUSPEND_AFTER_MS unmounts its page and loads it again when it
// comes back. Pages holding a live connection or work in progress are never
// suspended: terminals, files and transfers, remote desktops, the VM lab
// and the AI assistant.
import { useEffect, useRef, useState } from "react";

export const SUSPEND_AFTER_MS = 10 * 60_000;
const CHECK_EVERY_MS = 30_000;

const KEEP_ALIVE = /\/(terminal|files|transfers|remote|desktop|rdp|vnc|vmlab|lab|ai)(\/|$|\?)/;

export function keepsRunning(path: string) {
  return KEEP_ALIVE.test(path);
}

/** The tabs to suspend: hidden for longer than the limit and not kept running. */
export function suspendedPaths(paths: string[], visible: string[], lastSeen: Record<string, number>, now: number, limit = SUSPEND_AFTER_MS) {
  return paths.filter((path) => !visible.includes(path) && !keepsRunning(path) && now - (lastSeen[path] ?? now) > limit);
}

/** Tracks when each tab was last on screen and which ones are suspended now. */
export function useSuspendedTabs(paths: string[], visible: string[]) {
  const lastSeen = useRef<Record<string, number>>({});
  const [now, setNow] = useState(() => Date.now());
  const stamp = Date.now();
  for (const path of visible) lastSeen.current[path] = stamp;
  for (const path of paths) lastSeen.current[path] ??= stamp;
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), CHECK_EVERY_MS);
    return () => window.clearInterval(timer);
  }, []);
  return new Set(suspendedPaths(paths, visible, lastSeen.current, now));
}
