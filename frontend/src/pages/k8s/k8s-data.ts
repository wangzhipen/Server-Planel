import { useEffect, useRef, useState } from "react";

import { v8Api, v8K8sWatchURL } from "@/api/v8";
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

/**
 * A live list: one EventSource per page, fed by the panel's shared watch.
 * Every (re)connection starts with a RESET snapshot, so dropped connections
 * heal on their own. A page hidden for five minutes disconnects to leave the
 * Agent channel to terminals and transfers, and reconnects when shown.
 */
export function useK8sLive(clusterId: string, resource: string, namespace: string, enabled = true) {
  const [items, setItems] = useState<Map<string, K8sObject>>(new Map());
  const [state, setState] = useState<{ live: boolean; synced: boolean; error: string }>({ live: false, synced: false, error: "" });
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
    setItems(new Map());
    setState({ live: false, synced: false, error: "" });
    if (!enabled || !visible || !inFront || !clusterId || !resource || typeof EventSource === "undefined") return;
    const source = new EventSource(v8K8sWatchURL(clusterId, resource, namespace), { withCredentials: true });
    let failures = 0;
    source.onopen = () => { failures = 0; setState((s) => ({ ...s, live: true, error: "" })); };
    source.onmessage = (message) => {
      let event: { type: string; object?: K8sObject; items?: K8sObject[]; message?: string };
      try { event = JSON.parse(message.data); } catch { return; }
      if (event.type === "RESET") {
        setItems(new Map((event.items || []).map((item) => [key(item), item])));
        setState({ live: true, synced: true, error: "" });
      } else if (event.type === "STATUS") {
        setState((s) => ({ ...s, error: event.message || "" }));
      } else if (event.object) {
        const object = event.object;
        setItems((current) => {
          const next = new Map(current);
          if (event.type === "DELETED") next.delete(key(object));
          else next.set(key(object), object);
          return next;
        });
      }
    };
    source.onerror = () => {
      failures++;
      setState((s) => ({ ...s, live: false }));
      // EventSource retries by itself; a request the server refuses (403,
      // 400) closes it for good, which the page reports.
      if (source.readyState === EventSource.CLOSED || failures > 20) {
        source.close();
        setState((s) => ({ ...s, live: false, error: s.error || "live updates are unavailable" }));
      }
    };
    return () => source.close();
  }, [clusterId, resource, namespace, enabled, visible, inFront]);
  return { items: [...items.values()], ...state, paused: !visible || !inFront };
}
