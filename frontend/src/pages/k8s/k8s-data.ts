import { useEffect, useRef, useState } from "react";

import { v8Api, v8K8sWatchStreamsURL } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useWorkbenchVisible } from "@/layouts/workbench-context";
import type { K8sCluster, K8sObject, K8sResource } from "./k8s-format";
import { meta } from "./k8s-format";

export function useK8sClusters() {
  return useV8Query("k8s-clusters", async (signal) => {
    const response = await v8Api.listK8sClusters({ signal });
    return { clusters: (response.clusters || []) as K8sCluster[], resources: (response.resources || []) as K8sResource[] };
  }, [], { staleWhileRevalidate: true });
}

export function useSession() {
  return useV8Query("current-session", (signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true });
}

const key = (object: K8sObject) => meta(object).uid || `${meta(object).namespace}/${meta(object).name}`;

/** How long a hidden browser tab keeps its live lists open. */
const HIDDEN_GRACE_MS = 5 * 60 * 1000;
/** How long a workbench page in the background keeps them: the browser
 * allows only six connections to the panel, and every open page's streams
 * count, so pages left behind would starve the one in front. */
const BACKGROUND_GRACE_MS = 20 * 1000;

type LiveEvent = { stream?: string; type: string; object?: K8sObject; items?: K8sObject[]; message?: string };
type StreamState = { items: Map<string, K8sObject>; live: boolean; synced: boolean; error: string };
export type LiveSnapshot = { items: K8sObject[]; live: boolean; synced: boolean; error: string };
type Listener = (snapshot: LiveSnapshot) => void;

/** How long a list nobody shows stays on the shared connection, so moving
 * between pages does not reconnect for every list. */
const RELEASE_GRACE_MS = 3_000;
const EMPTY: LiveSnapshot = { items: [], live: false, synced: false, error: "" };

/**
 * One EventSource per cluster for every live list on the page. The panel is
 * served over HTTP/1.1, where the browser opens at most six connections to
 * it: one connection per list (a page shows three or four, a detail dialog
 * two more) left no room for ordinary requests, which then queued without
 * end. The mux asks for all wanted lists on one connection; when the set
 * changes it opens the new connection first and drops the old one once the
 * new one is up. Every (re)connection starts each list with a RESET.
 */
class WatchMux {
  private listeners = new Map<string, Set<Listener>>();
  private states = new Map<string, StreamState>();
  private source?: EventSource;
  private pending?: EventSource;
  private streamsKey = "";
  private timer?: number;
  private failures = 0;

  constructor(private clusterId: string) {}

  add(stream: string, listener: Listener) {
    let set = this.listeners.get(stream);
    if (!set) this.listeners.set(stream, (set = new Set()));
    set.add(listener);
    const state = this.states.get(stream);
    if (state) listener(this.snapshot(state));
    this.schedule(0);
    return () => {
      set!.delete(listener);
      if (set!.size === 0) this.schedule(RELEASE_GRACE_MS);
    };
  }

  private wanted() {
    return [...this.listeners].filter(([, set]) => set.size > 0).map(([stream]) => stream).sort();
  }

  private schedule(delay: number) {
    window.clearTimeout(this.timer);
    this.timer = window.setTimeout(() => this.connect(), delay);
  }

  private connect() {
    const streams = this.wanted();
    for (const stream of [...this.states.keys()]) if (!streams.includes(stream)) this.states.delete(stream);
    for (const stream of [...this.listeners.keys()]) if (!streams.includes(stream)) this.listeners.delete(stream);
    const wantedKey = streams.join(",");
    if (wantedKey === this.streamsKey && (this.source || this.pending)) return;
    this.streamsKey = wantedKey;
    this.pending?.close();
    this.pending = undefined;
    if (!streams.length) {
      this.source?.close();
      this.source = undefined;
      muxes.delete(this.clusterId);
      return;
    }
    for (const stream of streams) if (!this.states.has(stream)) this.states.set(stream, { items: new Map(), live: false, synced: false, error: "" });
    const next = new EventSource(v8K8sWatchStreamsURL(this.clusterId, streams), { withCredentials: true });
    this.pending = next;
    next.onopen = () => {
      if (this.pending === next) {
        this.source?.close();
        this.source = next;
        this.pending = undefined;
      }
      this.failures = 0;
      this.update(streams, (state) => { state.live = true; state.error = ""; });
    };
    next.onmessage = (message) => {
      if (next !== this.source) return;
      let event: LiveEvent;
      try { event = JSON.parse(message.data); } catch { return; }
      const state = event.stream ? this.states.get(event.stream) : undefined;
      if (!state || !event.stream) return;
      if (event.type === "RESET") {
        state.items = new Map((event.items || []).map((item) => [key(item), item]));
        state.synced = true;
        state.live = true;
        state.error = "";
      } else if (event.type === "STATUS") {
        state.error = event.message || "";
      } else if (event.object) {
        if (event.type === "DELETED") state.items.delete(key(event.object));
        else state.items.set(key(event.object), event.object);
      }
      this.emit(event.stream);
    };
    next.onerror = () => {
      if (next !== this.source && next !== this.pending) return;
      this.failures++;
      this.update(streams, (state) => { state.live = false; });
      // EventSource retries by itself; a refused request closes it for good.
      if (next.readyState === EventSource.CLOSED || this.failures > 20) {
        next.close();
        if (this.source === next) this.source = undefined;
        if (this.pending === next) this.pending = undefined;
        this.update(streams, (state) => { state.error = state.error || "live updates are unavailable"; });
        this.streamsKey = "";
        if (this.failures <= 20) this.schedule(5_000);
      }
    };
  }

  private update(streams: string[], change: (state: StreamState) => void) {
    for (const stream of streams) {
      const state = this.states.get(stream);
      if (!state) continue;
      change(state);
      this.emit(stream);
    }
  }

  private snapshot(state: StreamState): LiveSnapshot {
    return { items: [...state.items.values()], live: state.live, synced: state.synced, error: state.error };
  }

  private emit(stream: string) {
    const state = this.states.get(stream);
    if (!state) return;
    const snapshot = this.snapshot(state);
    for (const listener of this.listeners.get(stream) || []) listener(snapshot);
  }
}

const muxes = new Map<string, WatchMux>();

function watchMux(clusterId: string) {
  let found = muxes.get(clusterId);
  if (!found) muxes.set(clusterId, (found = new WatchMux(clusterId)));
  return found;
}

/**
 * A live list fed by the panel's shared watch over the page's one watch
 * connection (see WatchMux). A page hidden for five minutes, or left in the
 * background, stops asking for its lists and gets them again when shown.
 */
export function useK8sLive(clusterId: string, resource: string, namespace: string, enabled = true) {
  const [snapshot, setSnapshot] = useState<LiveSnapshot>(EMPTY);
  const [visible, setVisible] = useState(() => typeof document === "undefined" || !document.hidden);
  const timer = useRef<number>();
  const front = useWorkbenchVisible();
  const [inFront, setInFront] = useState(front);
  useEffect(() => {
    if (front) { setInFront(true); return; }
    const pause = window.setTimeout(() => setInFront(false), BACKGROUND_GRACE_MS);
    return () => window.clearTimeout(pause);
  }, [front]);
  useEffect(() => {
    const onChange = () => {
      window.clearTimeout(timer.current);
      if (!document.hidden) setVisible(true);
      else timer.current = window.setTimeout(() => setVisible(false), HIDDEN_GRACE_MS);
    };
    document.addEventListener("visibilitychange", onChange);
    return () => { document.removeEventListener("visibilitychange", onChange); window.clearTimeout(timer.current); };
  }, []);
  useEffect(() => {
    setSnapshot(EMPTY);
    if (!enabled || !visible || !inFront || !clusterId || !resource || typeof EventSource === "undefined") return;
    return watchMux(clusterId).add(`${resource}:${namespace}`, setSnapshot);
  }, [clusterId, resource, namespace, enabled, visible, inFront]);
  return { ...snapshot, paused: !visible || !inFront };
}
