// AI changes waiting for this user's confirmation, in the client (plans CA4,
// CA7). The tray gets a number; each new change is announced in the native
// notification card with what it does and to which host. The card's Approve
// and Decline come back here and are carried out by this signed-in page, the
// same way as in the inbox: never for a high-risk (L3) change, which is
// confirmed twice in the main window.
import "@/i18n/pages/ai-notice";
import { useEffect, useRef, useState } from "react";
import { v8Api } from "@/api/v8";
import { isHighRisk, loadWaiting, OPEN_INBOX_EVENT, type WaitingAction } from "@/components/inbox-waiting";
import { inboxChanged, onInboxChanged } from "@/lib/inbox";
import { desktopPost } from "@/lib/desktop";
import { decideInChat } from "@/lib/ai-card-decide";
import { useI18n, type Translator } from "@/i18n";
import { useNativeEvent } from "@/desktop/native";

const POLL_MS = 30_000;
/** Changes older than this when the window starts were already there; the tray counts them. */
const FRESH_MS = 10 * 60_000;

/** The changes to announce: not seen before, and new when first seen. */
export function freshWaiting(items: readonly WaitingAction[], seen: Set<string>, first: boolean, now: number) {
  const fresh = items.filter((item) => !seen.has(item.id) && (!first || now - Date.parse(item.createdAt) < FRESH_MS));
  for (const item of items) seen.add(item.id);
  return fresh;
}

/**
 * Announced changes that are no longer waiting: approved or declined in the
 * page, expired or run. Their card notices are withdrawn (found in acceptance,
 * r390, where a card stayed after the change was handled). They are dropped
 * from announced.
 */
export function goneWaiting(items: readonly WaitingAction[], announced: Set<string>) {
  const present = new Set(items.map((item) => item.id));
  const gone = [...announced].filter((id) => !present.has(id));
  for (const id of gone) announced.delete(id);
  return gone;
}

/** What the card says about one change: the action, the host, a little detail. */
export function waitingNotice(item: WaitingAction, t: Translator, hostName: (id?: string) => string) {
  const high = isHighRisk(item);
  const host = item.hostId ? hostName(item.hostId) : "";
  const [action = item.tool, ...rest] = item.summary.split("\n").filter((line) => line.trim());
  const detail = rest.slice(0, 2).join("\n").slice(0, 240);
  return {
    t: "aiNotice",
    id: item.id,
    risk: high ? "L3" : item.risk,
    title: t(high ? "aiNotice.titleHigh" : "aiNotice.title", { tool: action.slice(0, 80) }),
    body: [host ? t("aiNotice.onHost", { host }) : "", detail].filter(Boolean).join("\n"),
  };
}

export function useTrayWaiting(enabled: boolean, hostName: (id?: string) => string = (id) => id || "") {
  const { t } = useI18n();
  const [items, setItems] = useState<WaitingAction[]>([]);
  const [tick, setTick] = useState(0);
  const seen = useRef(new Set<string>());
  const first = useRef(true);
  const announced = useRef(new Set<string>());
  const latest = useRef(items);
  latest.current = items;
  const words = useRef({ t, hostName });
  words.current = { t, hostName };
  useNativeEvent("resume", () => setTick((value) => value + 1));
  // A change handled in the inbox or the chat leaves the card at once, not at the next poll.
  useEffect(() => onInboxChanged(() => setTick((value) => value + 1)), []);
  useNativeEvent("showWaiting", () => window.dispatchEvent(new CustomEvent(OPEN_INBOX_EVENT, { detail: { section: "waiting" } })));
  // The card's Approve or Decline, carried out in this signed-in page.
  useNativeEvent("aiDecide", (event) => {
    const card = String(event.card || "");
    const item = latest.current.find((entry) => entry.id === event.id);
    const answer = (ok: boolean, text: string) => desktopPost({ t: "aiDecided", id: card, on: ok, content: text });
    if (!item) return answer(false, words.current.t("aiNotice.gone"));
    if (event.approve === true && isHighRisk(item)) {
      // Never from the card: the main window asks twice.
      window.dispatchEvent(new CustomEvent(OPEN_INBOX_EVENT, { detail: { section: "waiting" } }));
      return answer(false, words.current.t("aiNotice.highHint"));
    }
    const approve = event.approve === true;
    // The conversation is open here: the chat answers its card and carries on.
    if (item.conversationId && decideInChat({ conversationId: item.conversationId, tool: item.tool, summary: item.summary, approve })) {
      answer(true, words.current.t(approve ? "aiNotice.inChat" : "aiNotice.rejected"));
      // A decline is also made by the waiting item's own id: should the chat
      // have taken a look-alike card, this one is still declined (bug 24).
      if (!approve) window.setTimeout(() => { void v8Api.call("POST", `/api/v8/ai/waiting/${encodeURIComponent(item.id)}/reject`).catch(() => undefined).finally(() => inboxChanged()); }, 1500);
      return;
    }
    const path = `/api/v8/ai/waiting/${encodeURIComponent(item.id)}/${approve ? "confirm" : "reject"}`;
    void v8Api.call<{ action?: { status?: string; error?: string } }>("POST", path, approve ? { highRisk: false } : undefined)
      .then((response) => {
        if (!approve) return answer(true, words.current.t("aiNotice.rejected"));
        const action = response.action || {};
        return action.status === "success" ? answer(true, words.current.t("aiNotice.done")) : answer(false, words.current.t("aiNotice.failed", { error: String(action.error || "").slice(0, 160) }));
      })
      .catch(() => answer(false, words.current.t("aiNotice.gone")))
      .finally(() => { inboxChanged(); setTick((value) => value + 1); });
  });
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    const read = () => loadWaiting(controller.signal).then((list) => {
      setItems(list);
      const fresh = freshWaiting(list, seen.current, first.current, Date.now());
      first.current = false;
      for (const id of goneWaiting(list, announced.current)) desktopPost({ t: "aiNoticeGone", id });
      for (const item of fresh) {
        announced.current.add(item.id);
        desktopPost(waitingNotice(item, words.current.t, words.current.hostName));
      }
    }).catch(() => undefined);
    void read();
    const timer = window.setInterval(read, POLL_MS);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [enabled, tick]);
  useEffect(() => { desktopPost({ t: "trayWaiting", count: enabled ? items.length : 0 }); }, [enabled, items.length]);
  // A closed window stops counting for its panel.
  useEffect(() => () => desktopPost({ t: "trayWaiting", count: 0 }), []);
}

const DUTY_POLL_MS = 60_000;

/** The tray's number is what needs the user on the duty card (design D),
 * and its tooltip carries the days-without-you count. Only the count goes
 * to the client, never what the items are. */
export function dutyTray(feed: { groups?: Array<{ group: string; total: number }>; streak?: number } | undefined) {
  const decide = feed?.groups?.find((group) => group.group === "decide")?.total || 0;
  return { t: "trayDuty", count: decide, streak: feed?.streak || 0 };
}

export function useTrayDuty(enabled: boolean) {
  const [tick, setTick] = useState(0);
  useNativeEvent("resume", () => setTick((value) => value + 1));
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    const read = () => v8Api.call<{ groups?: Array<{ group: string; total: number }>; streak?: number }>("GET", "/api/v8/dashboard/duty", undefined, { signal: controller.signal })
      .then((feed) => desktopPost(dutyTray(feed)))
      .catch(() => undefined);
    void read();
    const timer = window.setInterval(read, DUTY_POLL_MS);
    return () => { controller.abort(); window.clearInterval(timer); };
  }, [enabled, tick]);
  // A closed window stops counting for its panel.
  useEffect(() => () => desktopPost({ t: "trayDuty", count: 0, streak: 0 }), []);
}
