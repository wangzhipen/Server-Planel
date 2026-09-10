import { useEffect } from "react";

import { invalidateAsyncCache } from "./use-async";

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

function invalidateForEvent(event: RuntimeEvent) {
  const type = event.type.toLowerCase();
  const host = event.hostId || "";
  invalidateAsyncCache((key) => {
    const value = key.toLowerCase();
    if (host && value.includes(host.toLowerCase())) return true;
    if (type.startsWith("host."))
      return (
        value.includes("host") ||
        value.includes("workspace") ||
        value.includes("dashboard")
      );
    if (type.startsWith("task."))
      return (
        value.includes("task") ||
        value.includes("transfer") ||
        value.includes("software") ||
        value.includes("backup") ||
        value.includes("deployment")
      );
    if (type.startsWith("software."))
      return (
        value.includes("software") ||
        value.includes("catalog") ||
        value.includes("compatibility")
      );
    if (type.startsWith("application."))
      return value.includes("app") || value.includes("dashboard");
    if (type.startsWith("deployment."))
      return value.includes("deployment") || value.includes("task");
    if (type.startsWith("backup.") || type.startsWith("restore."))
      return (
        value.includes("backup") ||
        value.includes("restore") ||
        value.includes("task")
      );
    if (type.startsWith("notification.")) return value.includes("notification");
    if (type.startsWith("ai."))
      return value.includes("ai") || value.includes("conversation");
    return false;
  });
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
