import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { BellOff, X } from "lucide-react";
import { desktopPost } from "@/lib/desktop";
import { cn } from "@/lib/utils";
import { onNativeEvent } from "@/desktop/native";
import { PlainButton } from "@/components/ui/plain-button";

// The notification card's page. It runs in its own small window in the corner
// of the screen, with no panel and no session: everything it shows arrives
// with the notice, and its buttons only tell the program what was chosen.

type Notice = { id: string; title: string; body: string; severity: string; panel: string; canOpen: boolean; canSnooze: boolean; canAck?: boolean; pinned?: boolean; lang: string };

const shownFor = 8_000;
const stackLimit = 3;

const severityBar: Record<string, string> = {
  critical: "bg-destructive",
  error: "bg-destructive",
  warning: "bg-amber-500",
  info: "bg-primary",
};

export function NotificationCard() {
  const [notices, setNotices] = useState<Notice[]>([]);
  const [hovered, setHovered] = useState(false);
  const [english, setEnglish] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const tx = (zh: string, en: string) => english ? en : zh;

  useEffect(() => onNativeEvent((event) => {
    if (event.t !== "notice") return;
    const notice = event as unknown as Notice & { dark?: boolean };
    document.documentElement.classList.toggle("dark", notice.dark === true);
    setEnglish(String(notice.lang || "").startsWith("en"));
    setNotices((list) => [notice, ...list.filter((item) => item.id !== notice.id)].slice(0, stackLimit));
  }), []);

  // The window is as tall as what it shows, and hidden when nothing is left.
  useLayoutEffect(() => {
    const height = notices.length && box.current ? Math.ceil(box.current.getBoundingClientRect().height) : 0;
    desktopPost({ t: "cardSize", height });
  }, [notices, english]);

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
    <div ref={box} className="flex flex-col gap-2 p-0" onMouseEnter={() => setHovered(true)} onMouseLeave={() => setHovered(false)}>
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
            {notice.body && <p className="mt-1 line-clamp-3 text-xs text-muted-foreground">{notice.body}</p>}
            <div className="mt-2 flex flex-wrap items-center gap-1.5">
              {notice.canOpen && <PlainButton type="button" className="rounded-md bg-primary px-2.5 py-1 text-xs font-medium text-primary-foreground hover:opacity-90" onClick={() => { desktopPost({ t: "cardOpen", id: notice.id }); dismiss(notice.id); }}>{tx("查看", "View")}</PlainButton>}
              {notice.canAck && <PlainButton type="button" className="rounded-md border px-2.5 py-1 text-xs hover:bg-muted" onClick={() => { desktopPost({ t: "cardAck", id: notice.id }); dismiss(notice.id); }}>{tx("确认", "Acknowledge")}</PlainButton>}
              {notice.canSnooze && <PlainButton type="button" className="rounded-md border px-2.5 py-1 text-xs hover:bg-muted" onClick={() => { desktopPost({ t: "cardSnooze", id: notice.id }); dismiss(notice.id); }}>{tx("1 小时内不再提醒", "Not again for an hour")}</PlainButton>}
            </div>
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
