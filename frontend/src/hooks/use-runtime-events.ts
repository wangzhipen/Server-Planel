import { useEffect } from "react";

import { invalidateAsyncCache } from "./use-async";
import { metricsRefreshes, runtimeEventInvalidatesKey } from "@/lib/runtime-invalidation";

export interface RuntimeEvent {
  type: string;
  resource?: string;
  hostId?: string;
  taskId?: string;
  conversationId?: string;
  requestId?: string;
  timestamp?: string;
  data?: Record<string, unknown>;
}

const EVENT_TYPES = [
  "message",
  "runtime.ready",
  "version_changed",
  "contract_changed",
  "feature_changed",
  "permission_changed",
  "agent_changed",
  "host.added",
  "host.updated",
  "host.removed",
  "host.online",
  "host.offline",
  "host.metrics_changed",
  "host.permission_changed",
  "task.created",
  "task.progress",
  "task.completed",
  "task.failed",
  "task.cancelled",
  "software.changed",
  "application.changed",
  "deployment.changed",
  "backup.changed",
  "restore.changed",
  "notification.created",
  "ai.accepted",
  "ai.context",
  "ai.provider",
  "ai.tool",
  "ai.verification",
  "ai.completed",
  "ai.failed",
] as const;

let source: EventSource | undefined;
let consumers = 0;
let connected = false;

function setConnectionState(value: boolean) {
  if (connected === value) return;
  connected = value;
  if (typeof window !== "undefined") {
    window.dispatchEvent(
      new CustomEvent("server-panel:runtime-events-status", {
        detail: { connected },
      }),
    );
  }
}

// Every host reports metrics every few seconds; refreshing the reads they
// touch on each sample restarted (and aborted) the same requests in a loop.
// Metrics refreshes are coalesced to one per interval per host.
const METRICS_REFRESH_MS = 15_000;
const metricsTimers = new Map<string, number>();

function invalidateForEvent(event: RuntimeEvent) {
  if (event.type === "host.metrics_changed") {
    if (typeof window === "undefined") return;
    for (const { timer, matches } of metricsRefreshes(event.hostId || "")) {
      if (metricsTimers.has(timer)) continue;
      metricsTimers.set(timer, window.setTimeout(() => {
        metricsTimers.delete(timer);
        invalidateAsyncCache(matches);
      }, METRICS_REFRESH_MS));
    }
    return;
  }
  invalidateAsyncCache((key) => runtimeEventInvalidatesKey(event,key));
}

function handleEvent(event: Event) {
  let payload: RuntimeEvent;
  try {
    payload = JSON.parse((event as MessageEvent).data || "{}");
  } catch {
    return;
  }
  if (!payload.type) payload.type = event.type || "message";
  invalidateForEvent(payload);
  if (typeof window !== "undefined") {
    window.dispatchEvent(
      new CustomEvent<RuntimeEvent>("server-panel:runtime-event", {
        detail: payload,
      }),
    );
  }
}

function openSource() {
  if (
    source ||
    typeof window === "undefined" ||
    typeof EventSource === "undefined"
  )
    return;
  const next = new EventSource("/api/v8/runtime/events", {
    withCredentials: true,
  });
  source = next;
  next.onopen = () => setConnectionState(true);
  next.onerror = () => setConnectionState(false);
  for (const type of EVENT_TYPES) next.addEventListener(type, handleEvent);
}

function closeSource() {
  if (consumers > 0 || !source) return;
  source.close();
  source = undefined;
  for (const timer of metricsTimers.values()) window.clearTimeout(timer);
  metricsTimers.clear();
  setConnectionState(false);
}

export function useRuntimeEvents() {
  useEffect(() => {
    consumers += 1;
    openSource();
    return () => {
      consumers = Math.max(0, consumers - 1);
      closeSource();
    };
  }, []);
}

export function runtimeEventsConnected() {
  return connected;
}
