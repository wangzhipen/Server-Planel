import { useEffect, useRef } from "react";

export function useTaskPolling({
  enabled,
  intervalMs = 5000,
  onPoll,
}: {
  enabled: boolean;
  intervalMs?: number;
  onPoll: () => void | Promise<void>;
}) {
  const callback = useRef(onPoll);
  callback.current = onPoll;
  useEffect(() => {
    if (!enabled) return;
    const timer = window.setInterval(() => void callback.current(), intervalMs);
    return () => window.clearInterval(timer);
  }, [enabled, intervalMs]);
}
