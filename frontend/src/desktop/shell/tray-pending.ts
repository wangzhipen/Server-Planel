// "Waiting for me" in the client's tray (plan C-11): the items that need the
// user, each with its one step in the tray menu. The menu sends the step
// back here; this signed-in page carries it out the same way the inbox does,
// and the tray shows the answer in a balloon. A high-risk AI change is never
// approved from the menu: it opens the window, which asks twice.
import "@/i18n/pages/pending";
import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { loadWaiting } from "@/components/inbox-waiting";
import { inboxChanged, onInboxChanged } from "@/lib/inbox";
import { desktopPost } from "@/lib/desktop";
import { actAllowed, loadMcpApprovals, loadRollouts, pendingItems, runPendingAct, unackedAlerts, type PendingAlert, type PendingItem } from "@/lib/pending";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { useNativeEvent } from "@/desktop/native";

const POLL_MS = 45_000;

/** What goes to the tray: ids, kinds, short titles and the steps; nothing else. */
export function trayPending(items: readonly PendingItem[]) {
  return { t: "trayPending", items: items.map(({ id, kind, title, acts }) => ({ id, kind, title, acts })) };
}

export function useTrayPending(enabled: boolean, admin: boolean, onNavigate: (path: string) => void) {
  const { t } = useI18n();
  const [items, setItems] = useState<PendingItem[]>([]);
  const [tick, setTick] = useState(0);
  const latest = useRef(items);
  latest.current = items;
  const words = useRef({ t, onNavigate });
  words.current = { t, onNavigate };
  useNativeEvent("resume", () => setTick((value) => value + 1));
  useEffect(() => onInboxChanged(() => setTick((value) => value + 1)), []);
  useNativeEvent("pendingAct", (event) => {
    const item = latest.current.find((entry) => entry.id === event.id && entry.kind === event.kind);
    const act = String(event.act || "");
    const { t: say, onNavigate: go } = words.current;
    if (!item || !actAllowed(item, act)) {
      desktopPost({ t: "pendingDone", on: false, content: say("pending.gone") });
      setTick((value) => value + 1);
      return;
    }
    if (act === "open") {
      go(item.path);
      return;
    }
    void runPendingAct(item, act, say)
      .then((result) => desktopPost({ t: "pendingDone", on: result.ok, content: result.text }))
      .catch((error) => desktopPost({ t: "pendingDone", on: false, content: `${say("pending.actFailed")}: ${errorMessage(error, say)}` }))
      .finally(() => { inboxChanged(); setTick((value) => value + 1); });
  });
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    const read = async () => {
      const { signal } = controller;
      const [alerts, waiting, approvals, rollouts] = await Promise.all([
        v8Api.call<{ events?: PendingAlert[] }>("GET", "/api/v8/alert-center/events?state=firing&topLevel=1&limit=50", undefined, { signal }).then((response) => unackedAlerts(response.events || [])).catch(() => []),
        loadWaiting(signal).catch(() => []),
        admin ? loadMcpApprovals(signal).catch(() => []) : Promise.resolve([]),
        admin ? loadRollouts(signal).catch(() => []) : Promise.resolve([]),
      ]);
      if (!signal.aborted) setItems(pendingItems({ alerts, waiting, approvals, rollouts }, words.current.t));
    };
    void read();
    const timer = window.setInterval(() => void read(), POLL_MS);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [enabled, admin, tick]);
  const message = JSON.stringify(trayPending(enabled ? items : []));
  useEffect(() => { desktopPost(JSON.parse(message)); }, [message]);
  // A closed window stops listing for its panel.
  useEffect(() => () => desktopPost({ t: "trayPending", items: [] }), []);
}
