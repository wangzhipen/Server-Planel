import { useEffect, useRef, useState } from "react";
import { eventRefreshScheduler, type RefreshClock } from "../lib/event-refresh-scheduler";
import {
  runtimeEventsConnected,
  type RuntimeEvent,
} from "./use-runtime-events";
import { useWorkbenchVisible } from "@/layouts/workbench-context";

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
  const workbenchVisible = useWorkbenchVisible();
  const shouldPoll = enabled && workbenchVisible;
  const callback = useRef(onPoll);
  callback.current = onPoll;
  const eventTypesKey = JSON.stringify(eventTypes || []);
  const clock = useRef<RefreshClock>({ lastPoll: undefined });
  useEffect(() => { clock.current.lastPoll = undefined; }, [taskId, hostId, enabled]);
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
    if (!shouldPoll) return;
    const types = JSON.parse(eventTypesKey) as string[];
    const scheduler = eventRefreshScheduler(clock.current, intervalMs, () => void callback.current());
    const onEvent = (event: Event) => {
      const detail = (event as CustomEvent<RuntimeEvent>).detail;
      if (!detail) return;
      if (taskId && detail.taskId && detail.taskId !== taskId) return;
      if (hostId && detail.hostId && detail.hostId !== hostId) return;
      const allowed =
        types.length > 0
          ? types.includes(detail.type)
          : detail.type.startsWith("task.") ||
            detail.type.startsWith("host.") ||
            detail.type.endsWith(".changed");
      if (!allowed) return;
      // Coalesce stage bursts; terminal state is never held behind a timer.
      const terminal = ["task.completed", "task.failed", "task.cancelled"].includes(detail.type);
      scheduler.notify(terminal);
    };
    window.addEventListener("server-panel:runtime-event", onEvent);
    return () => {
      scheduler.dispose();
      window.removeEventListener("server-panel:runtime-event", onEvent);
    };
  }, [shouldPoll, taskId, hostId, eventTypesKey, intervalMs]);
  useEffect(() => {
    // SSE is the authoritative update path. Poll only while the single
    // global stream is unavailable, preserving a bounded fallback for old
    // deployments and transient reconnects.
    if (!shouldPoll || connected) return;
    const timer = window.setInterval(() => void callback.current(), intervalMs);
    return () => window.clearInterval(timer);
  }, [shouldPoll, connected, intervalMs]);
}
