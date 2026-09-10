import { useEffect, useRef, useState } from "react";
import {
  runtimeEventsConnected,
  type RuntimeEvent,
} from "./use-runtime-events";

export function useTaskPolling({
  enabled,
  intervalMs = 5000,
  onPoll,
  taskId,
  hostId,
  eventTypes,
}: {
  enabled: boolean;
  intervalMs?: number;
  onPoll: () => void | Promise<void>;
  taskId?: string;
  hostId?: string;
  eventTypes?: readonly string[];
}) {
  const callback = useRef(onPoll);
  callback.current = onPoll;
  const [connected, setConnected] = useState(runtimeEventsConnected());
  useEffect(() => {
    const onStatus = (event: Event) =>
      setConnected(
        Boolean(
          (event as CustomEvent<{ connected?: boolean }>).detail?.connected,
        ),
      );
    window.addEventListener("server-panel:runtime-events-status", onStatus);
    return () =>
      window.removeEventListener(
        "server-panel:runtime-events-status",
        onStatus,
      );
  }, []);
  useEffect(() => {
    if (!enabled) return;
    const onEvent = (event: Event) => {
      const detail = (event as CustomEvent<RuntimeEvent>).detail;
      if (!detail) return;
      if (taskId && detail.taskId && detail.taskId !== taskId) return;
      if (hostId && detail.hostId && detail.hostId !== hostId) return;
      const allowed =
        eventTypes && eventTypes.length > 0
          ? eventTypes.includes(detail.type)
          : detail.type.startsWith("task.") ||
            detail.type.startsWith("host.") ||
            detail.type.endsWith(".changed");
      if (allowed) void callback.current();
    };
    window.addEventListener("server-panel:runtime-event", onEvent);
    return () =>
      window.removeEventListener("server-panel:runtime-event", onEvent);
  }, [enabled, taskId, hostId, eventTypes]);
  useEffect(() => {
    // SSE is the authoritative update path. Poll only while the single
    // global stream is unavailable, preserving a bounded fallback for old
    // deployments and transient reconnects.
    if (!enabled || connected) return;
    const timer = window.setInterval(() => void callback.current(), intervalMs);
    return () => window.clearInterval(timer);
  }, [enabled, connected, intervalMs]);
}
