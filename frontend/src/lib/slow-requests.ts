import { localize } from "@/i18n";

// Tracks panel API requests in flight so a slow one (usually a command
// travelling through a host's Agent) can be shown after a moment instead of
// leaving the page silently waiting. Reads can be cancelled; a change already
// sent keeps running on the host, so it is only reported.

export type PendingRequest = { id: number; method: string; path: string; startedAt: number; cancel: () => void };

export const SLOW_AFTER_MS = 2000;

const pending = new Map<number, PendingRequest>();
const listeners = new Set<() => void>();
let snapshot: PendingRequest[] = [];
let nextId = 1;

function changed() {
  snapshot = [...pending.values()];
  listeners.forEach((listener) => listener());
}

export function subscribePending(listener: () => void) {
  listeners.add(listener);
  return () => listeners.delete(listener);
}

export function pendingRequests() {
  return snapshot;
}

/** A streamed reply counts until its headers arrive, so streams never look slow. */
export function tracked(path: string) {
  return path.startsWith("/api/");
}

export function isRead(method: string) {
  return method === "GET" || method === "HEAD";
}

function requestPath(input: RequestInfo | URL) {
  const raw = typeof input === "string" ? input : input instanceof URL ? input.href : input.url;
  try {
    const url = new URL(raw, window.location.href);
    return url.origin === window.location.origin ? url.pathname + url.search : "";
  } catch {
    return "";
  }
}

// A cancel the reader asked for is an error the page shows (with its retry),
// not a silent abort that leaves it loading.
function cancelled() {
  const error = new Error(localize("已取消等待", "Cancelled"));
  error.name = "CancelledError";
  return error;
}

let installed = false;

export function installSlowRequestTracking() {
  if (installed || typeof window === "undefined" || typeof window.fetch !== "function") return;
  installed = true;
  const original = window.fetch.bind(window);
  window.fetch = (input: RequestInfo | URL, init?: RequestInit) => {
    const path = requestPath(input);
    if (!tracked(path)) return original(input, init);
    const method = (init?.method || (input instanceof Request ? input.method : "GET")).toUpperCase();
    const controller = new AbortController();
    const outer = init?.signal ?? (input instanceof Request ? input.signal : undefined);
    if (outer) {
      if (outer.aborted) controller.abort(outer.reason);
      else outer.addEventListener("abort", () => controller.abort(outer.reason), { once: true });
    }
    const id = nextId++;
    pending.set(id, { id, method, path, startedAt: Date.now(), cancel: () => controller.abort(cancelled()) });
    changed();
    const done = () => {
      pending.delete(id);
      changed();
    };
    return original(input, { ...init, signal: controller.signal }).then(
      (response) => {
        done();
        return response;
      },
      (error) => {
        done();
        throw error;
      },
    );
  };
}
