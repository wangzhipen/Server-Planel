import { readSSEStream, type SSEMessage } from "@/lib/sse";

// An assistant turn or diagnostic runs on the panel, not on the connection
// that started it. These helpers watch one: a dropped connection only loses the
// view, and attaching again reads on from the last event seen.

/** How long a lost connection is retried before giving up on watching. */
const reattachWindowMs = 180_000;

/** The connection stayed lost; the run itself keeps going on the panel. */
export class RunUnreachable extends Error {}

export interface FollowRunOptions {
  runId: string;
  /** The stream already opened by the request that started the run. */
  first?: Response | null;
  signal: AbortSignal;
  onMessage: (message: SSEMessage) => void;
  onDropped?: () => void;
  onResumed?: () => void;
  /** Worded for the current language. */
  unreachableMessage: string;
  sessionExpiredMessage: string;
}

/** Reads a run to its end. "gone" means the panel no longer holds it. */
export async function followRun(options: FollowRunOptions): Promise<"done" | "gone"> {
  const { runId, signal } = options;
  let seen = 0;
  let response = options.first ?? null;
  let droppedAt = 0;
  let retries = 0;
  let reset = false;
  let handlerFailed = false;
  let handlerError: unknown;
  const consume = (message: SSEMessage) => {
    if (reset || message.event === "reset") { reset = true; return; }
    const seq = message.id && /^\d+$/.test(message.id) ? Number(message.id) : undefined;
    if (seq !== undefined && seq <= seen) return;
    try {
      options.onMessage(message);
      if (seq !== undefined) seen = seq;
      droppedAt = 0;
      retries = 0;
    } catch (error) {
      handlerFailed = true;
      handlerError = error;
      throw error;
    }
  };
  for (;;) {
    try {
      if (!response) {
        response = await fetch(`/api/v8/ai/runs/${encodeURIComponent(runId)}/events?from=${seen}`, { credentials: "include", signal });
        if (response.status === 404) return "gone";
        if (response.status === 401) {
          window.dispatchEvent(new CustomEvent("server-panel:session-expired"));
          throw new RunUnreachable(options.sessionExpiredMessage);
        }
        if (!response.ok) throw new TypeError(`attach ${response.status}`);
        options.onResumed?.();
      }
      // The panel always terminates frames with a blank line. A proxy can
      // close cleanly halfway through JSON. Replay it from the last good id.
      const result = await readSSEStream(response, consume, { requireTerminator: true });
      if (reset) return "gone";
      if (result.done) return "done";
    } catch (error) {
      if (handlerFailed) throw handlerError;
      if (signal.aborted || error instanceof RunUnreachable) throw error;
    }
    response = null;
    droppedAt = droppedAt || Date.now();
    if (Date.now() - droppedAt > reattachWindowMs) throw new RunUnreachable(options.unreachableMessage);
    options.onDropped?.();
    retries += 1;
    await new Promise((resolve) => window.setTimeout(resolve, Math.min(1000 * retries, 5000)));
    if (signal.aborted) throw new DOMException("Aborted", "AbortError");
  }
}

/** Stops a run on the panel, including the command it is waiting for. */
export async function cancelRun(runId: string) {
  const response = await fetch(`/api/v8/ai/runs/${encodeURIComponent(runId)}/cancel`, { method: "POST", credentials: "include", headers: { "Content-Type": "application/json" }, body: "{}", signal: AbortSignal.timeout(15000) });
  if (!response.ok) throw new Error(`Cancel failed (HTTP ${response.status})`);
  const result = await response.json() as { stopped?: boolean };
  if (result.stopped !== true) throw new Error("Cancellation requested; worker has not stopped yet");
}

export function newRunId() {
  return globalThis.crypto?.randomUUID?.() || `${Date.now()}-${Math.random().toString(36).slice(2)}`;
}
