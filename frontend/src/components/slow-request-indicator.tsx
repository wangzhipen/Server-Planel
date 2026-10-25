import { useEffect, useState, useSyncExternalStore } from "react";
import { Loader2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { SLOW_AFTER_MS, isRead, pendingRequests, subscribePending } from "@/lib/slow-requests";

/** A small notice once a panel request has waited more than two seconds. */
export function SlowRequestIndicator() {
  const { tx } = useI18n();
  const requests = useSyncExternalStore(subscribePending, pendingRequests);
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    if (!requests.length) return;
    const timer = window.setInterval(() => setNow(Date.now()), 500);
    return () => window.clearInterval(timer);
  }, [requests.length]);
  const slow = requests.filter((request) => now - request.startedAt >= SLOW_AFTER_MS);
  if (!slow.length) return null;
  const seconds = Math.floor((now - Math.min(...slow.map((request) => request.startedAt))) / 1000);
  const reads = slow.filter((request) => isRead(request.method));
  const viaHost = slow.some((request) => /\/hosts\/[^/]+\//.test(request.path) || /hostId=/.test(request.path));
  return (
    <div role="status" aria-live="polite" className="fixed bottom-4 left-1/2 z-50 flex max-w-[calc(100vw-2rem)] -translate-x-1/2 items-center gap-2 rounded-full border bg-background/95 px-3 py-1.5 text-xs text-muted-foreground shadow-md backdrop-blur">
      <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin" />
      <span className="truncate">
        {viaHost
          ? tx("正在经由主机执行，已等待 {seconds} 秒", "Running on the host, {seconds}s so far", { seconds })
          : tx("请求较慢，已等待 {seconds} 秒", "Still waiting, {seconds}s so far", { seconds })}
        {reads.length < slow.length ? tx("（已提交的操作会在主机上继续）", " (changes already sent keep running)") : ""}
      </span>
      {reads.length > 0 && (
        <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={() => reads.forEach((request) => request.cancel())}>
          <X className="mr-1 h-3 w-3" />
          {tx("取消", "Cancel")}
        </Button>
      )}
    </div>
  );
}
