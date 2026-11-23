import "@/i18n/pages/ai-notice";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { createTranslator } from "@/i18n";
import { BellOff, X } from "lucide-react";
import { desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { onNativeEvent } from "@/desktop/native";
import { PlainButton } from "@/components/ui/plain-button";

// The notification card's page. It runs in its own small window in the corner
// of the screen, with no panel and no session: everything it shows arrives
// with the notice, and its buttons only tell the program what was chosen.

type Notice = { id: string; title: string; body: string; severity: string; panel: string; canOpen: boolean; canSnooze: boolean; canAck?: boolean; pinned?: boolean; lang: string; ai?: boolean; canDecide?: boolean; high?: boolean };
/** An AI change being decided from the card (plan CA7): working, or what came of it. */
type Outcome = { working: true } | { working: false; ok: boolean; text: string };

const shownFor = 8_000;
const stackLimit = 3;
const pointerRest = 1_500;

const severityBar: Record<string, string> = {
  critical: "bg-destructive",
  error: "bg-destructive",
  warning: "bg-amber-500",
  info: "bg-primary",
};

export function NotificationCard() {
  const [notices, setNotices] = useState<Notice[]>([]);
  const [hovered, setHovered] = useState(false);
  // The card window often never hears mouseleave (C-01), so a pointer that
  // has rested for a moment counts as gone; moving again holds the card.
  const idle = useRef(0);
  const pointerHere = () => {
    setHovered(true);
    window.clearTimeout(idle.current);
    idle.current = window.setTimeout(() => setHovered(false), pointerRest);
  };
  const pointerGone = () => {
    window.clearTimeout(idle.current);
    setHovered(false);
  };
  useEffect(() => () => window.clearTimeout(idle.current), []);
  const [english, setEnglish] = useState(false);
  const [outcomes, setOutcomes] = useState<Record<string, Outcome>>({});
  const t = createTranslator(english ? "en-US" : "zh-CN");
  const box = useRef<HTMLDivElement>(null);
  const tx = (zh: string, en: string) => english ? en : zh;

  // The newest notice received: the client forgets only notices up to it
  // that are no longer shown, never one still on its way here.
  const seen = useRef(0);
  useEffect(() => onNativeEvent((event) => {
    if (event.t !== "notice") return;
    const notice = event as unknown as Notice & { dark?: boolean };
    seen.current = Math.max(seen.current, Number(notice.id) || 0);
    document.documentElement.classList.toggle("dark", notice.dark === true);
    setEnglish(String(notice.lang || "").startsWith("en"));
    setNotices((list) => [notice, ...list.filter((item) => item.id !== notice.id)].slice(0, stackLimit));
  }), []);
  useEffect(() => onNativeEvent((event) => {
    if (event.t !== "noticeResult") return;
    const id = String(event.id || "");
    setOutcomes((current) => ({ ...current, [id]: { working: false, ok: event.ok === true, text: String(event.text || "") } }));
    // The answer is read, then the notice goes.
    window.setTimeout(() => setNotices((list) => list.filter((item) => item.id !== id)), event.ok === true ? 4_000 : 8_000);
  }), []);
  // A change handled elsewhere is withdrawn by the client.
  useEffect(() => onNativeEvent((event) => {
    if (event.t !== "noticeGone") return;
    setNotices((list) => list.filter((item) => item.id !== String(event.id || "")));
  }), []);
  const decide = (id: string, approve: boolean) => {
    setOutcomes((current) => ({ ...current, [id]: { working: true } }));
    desktopPost({ t: approve ? "cardApprove" : "cardReject", id });
  };

  // The window is as tall as what it shows, and hidden when nothing is left.
  useLayoutEffect(() => {
    const height = notices.length && box.current ? Math.ceil(box.current.getBoundingClientRect().height) : 0;
    desktopPost({ t: "cardSize", height, shown: notices.map((notice) => notice.id), seen: seen.current });
  }, [notices, english, outcomes]);

  // Notices leave by themselves unless the pointer is resting on them; a
  // critical one stays until it is dealt with.
  useEffect(() => {
    if (hovered || !notices.some((item) => !item.pinned)) return;
    const timer = window.setTimeout(() => setNotices((list) => {
      const last = list.map((item) => item.pinned).lastIndexOf(false);
      return last < 0 ? list : list.filter((_, index) => index !== last);
    }), shownFor);
    return () => window.clearTimeout(timer);
  }, [hovered, notices]);

  const dismiss = (id: string) => setNotices((list) => list.filter((item) => item.id !== id));

  return (
    <div ref={box} className="flex flex-col gap-2 p-0" onMouseEnter={pointerHere} onMouseMove={pointerHere} onMouseLeave={pointerGone}>
      {notices.map((notice) => (
        <div key={notice.id} role="alert" className={cn("relative overflow-hidden rounded-lg border bg-card text-card-foreground shadow-lg", notice.pinned && "border-destructive/60 ring-1 ring-destructive/30")}>
          <span className={cn("absolute inset-y-0 left-0 w-1", severityBar[notice.severity] || severityBar.info)} aria-hidden="true" />
          <div className="py-2.5 pl-4 pr-2.5">
            <div className="flex items-start gap-2">
              <div className="min-w-0 flex-1">
                <p className="truncate text-body-sm font-semibold">{notice.title}</p>
                {notice.panel && <p className="truncate text-micro text-muted-foreground">{notice.panel}</p>}
              </div>
              <PlainButton type="button" className="rounded p-1 text-muted-foreground hover:bg-muted" title={tx("关闭", "Dismiss")} aria-label={tx("关闭", "Dismiss")} onClick={() => dismiss(notice.id)}><X className="h-3.5 w-3.5" /></PlainButton>
            </div>
            {notice.body && <p className="mt-1 line-clamp-3 whitespace-pre-line text-xs text-muted-foreground">{notice.body}</p>}
            {notice.ai && <AIDecision notice={notice} outcome={outcomes[notice.id]} t={t} onDecide={(approve) => decide(notice.id, approve)} onOpen={() => { desktopPost({ t: "cardOpen", id: notice.id }); dismiss(notice.id); }} />}
            {!notice.ai && <div className="mt-2 flex flex-wrap items-center gap-1.5">
              {notice.canOpen && <PlainButton type="button" className="rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground hover:opacity-90" onClick={() => { desktopPost({ t: "cardOpen", id: notice.id }); dismiss(notice.id); }}>{tx("查看", "View")}</PlainButton>}
              {notice.canAck && <PlainButton type="button" className="rounded-md border px-2.5 py-1 text-xs hover:bg-muted" onClick={() => { desktopPost({ t: "cardAck", id: notice.id }); dismiss(notice.id); }}>{tx("确认", "Acknowledge")}</PlainButton>}
              {notice.canSnooze && <PlainButton type="button" className="rounded-md border px-2.5 py-1 text-xs hover:bg-muted" onClick={() => { desktopPost({ t: "cardSnooze", id: notice.id }); dismiss(notice.id); }}>{tx("1 小时内不再提醒", "Not again for an hour")}</PlainButton>}
            </div>}
          </div>
        </div>
      ))}
      {notices.length > 0 && (
        <PlainButton type="button" className="ml-auto flex items-center gap-1 rounded px-1.5 py-0.5 text-micro text-muted-foreground hover:text-foreground" onClick={() => { desktopPost({ t: "cardMute", minutes: 60 }); setNotices([]); }}>
          <BellOff className="h-3 w-3" />{tx("暂停所有通知 1 小时", "Pause all notifications for an hour")}
        </PlainButton>
      )}
    </div>
  );
}

/** An AI change on the card: Approve and Decline for L1/L2, the main window for L3. */
function AIDecision({ notice, outcome, t, onDecide, onOpen }: { notice: Notice; outcome?: Outcome; t: ReturnType<typeof createTranslator>; onDecide: (approve: boolean) => void; onOpen: () => void }) {
  if (outcome && !outcome.working) return <p role="status" className={cn("mt-2 text-xs font-medium", outcome.ok ? "text-success" : "text-destructive")}>{outcome.text}</p>;
  const working = outcome?.working === true;
  return (
    <div className="mt-2 space-y-1.5">
      {notice.high && <p className="text-xs text-warning">{t("aiNotice.highHint")}</p>}
      <div className="flex flex-wrap items-center gap-1.5">
        {notice.canDecide && !notice.high && <PlainButton type="button" disabled={working} className="rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground hover:opacity-90 disabled:opacity-60" onClick={() => onDecide(true)}>{working ? t("aiNotice.working") : t("aiNotice.approve")}</PlainButton>}
        {notice.canDecide && !notice.high && <PlainButton type="button" disabled={working} className="rounded-md border px-2.5 py-1 text-xs hover:bg-muted disabled:opacity-60" onClick={() => onDecide(false)}>{t("aiNotice.reject")}</PlainButton>}
        {notice.canOpen && <PlainButton type="button" disabled={working} className={cn("rounded-md px-2.5 py-1 text-xs", notice.high ? "bg-primary font-medium text-primary-foreground hover:opacity-90" : "border hover:bg-muted")} onClick={onOpen}>{notice.high ? t("aiNotice.openMain") : t("aiNotice.view")}</PlainButton>}
      </div>
    </div>
  );
}
