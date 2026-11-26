import { useEffect, useState, useSyncExternalStore } from "react";
import { CloudOff, Loader2, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { SLOW_AFTER_MS, clearUnsent, describeUnsent, gatewayUnreachable, isRead, pendingRequests, subscribePending, subscribeUnsent, unsentRequests } from "@/lib/slow-requests";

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
  const slowPaths = slow.map((r) => `${r.method} ${r.path.split("?")[0]}`).join("\n");
  return (
    <div role="status" aria-live="polite" title={slowPaths} className="fixed bottom-4 left-1/2 z-50 flex max-w-[calc(100vw-2rem)] -translate-x-1/2 items-center gap-2 rounded-full border bg-background/95 px-3 py-1.5 text-xs text-muted-foreground shadow-md backdrop-blur">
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

/**
 * Changes that got no answer because the panel could not be reached. They
 * are not resent on their own (the panel may have run them before the line
 * dropped): once it answers again the notice says so, to check and redo.
 */
export function UnsentNotice() {
  const { tx } = useI18n();
  const requests = useSyncExternalStore(subscribeUnsent, unsentRequests);
  const [back, setBack] = useState(false);
  const count = requests.length;
  useEffect(() => {
    if (!count) { setBack(false); return; }
    let stopped = false;
    let timer = 0;
    const probe = async () => {
      const controller = new AbortController();
      const timeout = window.setTimeout(() => controller.abort(), 5_000);
      try {
        const response = await fetch("/health", { cache: "no-store", credentials: "omit", signal: controller.signal });
        if (!stopped && response.status < 500 && !gatewayUnreachable(response)) { setBack(true); return; }
      } catch {
        // still down
      } finally {
        window.clearTimeout(timeout);
      }
      if (!stopped) timer = window.setTimeout(() => void probe(), 5_000);
    };
    setBack(false);
    const onBack = () => setBack(true);
    window.addEventListener("server-panel:reconnected", onBack);
    timer = window.setTimeout(() => void probe(), 3_000);
    return () => { stopped = true; window.clearTimeout(timer); window.removeEventListener("server-panel:reconnected", onBack); };
  }, [count]);
  if (!count) return null;
  return (
    <div role="alert" className="fixed bottom-4 right-4 z-[260] w-[min(24rem,calc(100vw-2rem))] space-y-2 rounded-xl border border-warning/50 bg-background/95 p-3 text-xs shadow-lg backdrop-blur">
      <div className="flex items-start gap-2">
        <CloudOff className="mt-0.5 h-4 w-4 shrink-0 text-warning" />
        <div className="min-w-0 flex-1 space-y-1">
          <p className="text-sm font-medium">
            {back ? tx("面板已恢复连接", "The panel is back") : tx("面板连不上，{n} 个操作没有收到回应", "The panel cannot be reached: {n} change(s) got no answer", { n: count })}
          </p>
          <p className="text-muted-foreground">
            {back
              ? tx("下面的操作没有收到面板的回应，可能没有执行，也可能已经执行。请到对应页面确认后再决定是否重做，面板不会自动重发。", "These changes got no answer: they may or may not have run. Check on their pages before redoing them; nothing is resent on its own.")
              : tx("这些操作没有排队，面板恢复后不会自动重发，以免重复执行。恢复后这里会提示。", "They are not queued or resent on their own, so nothing runs twice. This notice says when the panel is back.")}
          </p>
          <ul className="max-h-32 space-y-0.5 overflow-y-auto font-mono text-micro">
            {requests.map((request) => <li key={request.id} className="truncate" title={request.method + " " + request.path}>{formatTimestamp(new Date(request.at).toISOString())} · {describeUnsent(request)}</li>)}
          </ul>
        </div>
        <Button size="sm" variant="ghost" className="h-6 px-2 text-xs" onClick={clearUnsent} aria-label={tx("知道了", "Dismiss")}><X className="h-3 w-3" /></Button>
      </div>
    </div>
  );
}
