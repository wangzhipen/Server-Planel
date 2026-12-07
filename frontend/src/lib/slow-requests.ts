import { localize } from "@/i18n";
import { noteOfflineAnswer } from "@/lib/offline-data";
import "@/i18n/pages/slow-requests";
import { translate } from "@/i18n";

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
  // The code editor's project search shows its own progress and stop button.
  if (/^\/api\/v8\/ide\/workspaces\/[^/]+\/search(\?|$)/.test(path)) return false;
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
  const error = new Error(translate("slowRequests.cancelled"));
  error.name = "CancelledError";
  return error;
}

// Changes that got no answer because the panel could not be reached: they
// are not queued or resent (the panel may have run them before the line
// dropped), only listed so the user can check and redo them once it is back.
export type UnsentRequest = { id: number; method: string; path: string; at: number };

export const UNSENT_LIMIT = 10;

let unsent: UnsentRequest[] = [];
const unsentListeners = new Set<() => void>();

export function subscribeUnsent(listener: () => void) {
  unsentListeners.add(listener);
  return () => unsentListeners.delete(listener);
}

export function unsentRequests() {
  return unsent;
}

export function noteUnsent(method: string, path: string, at = Date.now()) {
  unsent = [...unsent, { id: nextId++, method, path, at }].slice(-UNSENT_LIMIT);
  unsentListeners.forEach((listener) => listener());
  if (typeof window !== "undefined") window.dispatchEvent(new CustomEvent("server-panel:unsent", { detail: { method, path } }));
}

export function clearUnsent() {
  unsent = [];
  unsentListeners.forEach((listener) => listener());
}

/**
 * The browser could not reach the panel (fetch rejects with a TypeError), or
 * the desktop client's gateway said so; aborts and cancels do not count.
 */
export function unreachable(error: unknown) {
  return error instanceof TypeError;
}

export function gatewayUnreachable(response: Pick<Response, "status" | "headers">) {
  return response.status === 502 && response.headers.get("X-Gateway-Error") === "unreachable";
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
        noteOfflineAnswer(response.headers);
        if (!isRead(method) && gatewayUnreachable(response)) noteUnsent(method, path);
        return response;
      },
      (error) => {
        done();
        if (!isRead(method) && !controller.signal.aborted && unreachable(error)) noteUnsent(method, path);
        throw error;
      },
    );
  };
}

/** A short name for a change: its kind and the API path without ids' noise. */
export function describeUnsent(request: Pick<UnsentRequest, "method" | "path">) {
  const verb = request.method === "DELETE" ? translate("slowRequests.delete") : request.method === "POST" ? translate("slowRequests.submit") : translate("slowRequests.change");
  const path = request.path.split("?")[0].replace(/^\/api\/v\d+\//, "").split("/").map((part) => {
    if (part.length > 24) return part.slice(0, 10) + "…" + part.slice(-6);
    try { return decodeURIComponent(part); } catch { return part; }
  }).join("/");
  return `${verb} ${path}`;
}
