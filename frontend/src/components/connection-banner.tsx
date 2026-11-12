import { useCallback, useEffect, useRef, useState } from "react";
import { RefreshCw, WifiOff } from "lucide-react";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { PlainButton } from "@/components/ui/plain-button";

/** How long to wait between checks: quick while down, then backing off. */
export function retryDelay(failures: number) {
  return failures <= 0 ? 30_000 : Math.min(30_000, 2_000 * 2 ** Math.min(failures - 1, 4));
}

/** One probe of the panel; true when it answered at all. */
async function reachable(signal: AbortSignal) {
  try {
    const response = await fetch("/health", { cache: "no-store", credentials: "omit", signal });
    return response.status < 500;
  } catch {
    return false;
  }
}

/**
 * A strip across the top while the panel cannot be reached: the page keeps
 * what it last showed, checks again on its own and says when it is back.
 */
export function ConnectionBanner() {
  const { tx } = useI18n();
  const [down, setDown] = useState<{ since: number; failures: number } | null>(null);
  const [backAt, setBackAt] = useState(0);
  const timer = useRef<number>();
  const failures = useRef(0);
  const since = useRef(0);

  const check = useCallback(async () => {
    window.clearTimeout(timer.current);
    const controller = new AbortController();
    const timeout = window.setTimeout(() => controller.abort(), 8_000);
    const ok = navigator.onLine !== false && await reachable(controller.signal);
    window.clearTimeout(timeout);
    if (ok) {
      if (failures.current >= 2) {
        setBackAt(Date.now());
        window.dispatchEvent(new Event("server-panel:reconnected"));
      }
      failures.current = 0;
      setDown(null);
    } else {
      failures.current += 1;
      if (failures.current === 1) since.current = Date.now();
      // One miss can be a blip; say so from the second.
      if (failures.current >= 2) setDown({ since: since.current, failures: failures.current });
    }
    if (document.visibilityState === "visible") timer.current = window.setTimeout(() => void check(), retryDelay(failures.current));
  }, []);

  useEffect(() => {
    const onVisible = () => { if (document.visibilityState === "visible") void check(); else window.clearTimeout(timer.current); };
    const onOffline = () => { failures.current = Math.max(failures.current, 1); void check(); };
    window.addEventListener("online", onVisible);
    window.addEventListener("offline", onOffline);
    // A change the panel never answered: look now rather than at the next round.
    window.addEventListener("server-panel:unsent", onOffline);
    document.addEventListener("visibilitychange", onVisible);
    timer.current = window.setTimeout(() => void check(), retryDelay(0));
    return () => {
      window.clearTimeout(timer.current);
      window.removeEventListener("online", onVisible);
      window.removeEventListener("offline", onOffline);
      window.removeEventListener("server-panel:unsent", onOffline);
      document.removeEventListener("visibilitychange", onVisible);
    };
  }, [check]);

  useEffect(() => {
    if (!backAt) return;
    const hide = window.setTimeout(() => setBackAt(0), 4_000);
    return () => window.clearTimeout(hide);
  }, [backAt]);

  if (!down && !backAt) return null;
  return (
    <div role="status" aria-live="polite" className={`fixed inset-x-0 top-0 z-[250] flex items-center justify-center gap-2 px-3 py-1.5 text-xs shadow-sm border-b backdrop-blur ${down ? "border-warning/40 bg-warning/15 text-foreground" : "border-success/40 bg-success/15 text-foreground"}`}>
      {down ? <>
        <WifiOff className="h-3.5 w-3.5 shrink-0" />
        <span>{navigator.onLine === false ? tx("这台电脑断网了。", "This computer is offline.") : tx("面板暂时连不上。", "The panel cannot be reached right now.")}{tx("页面显示的是 {time} 之前的数据，正在自动重试（第 {n} 次）。", "What you see is from before {time}; retrying on its own (attempt {n}).", { time: formatTimestamp(new Date(down.since).toISOString()), n: String(down.failures) })}</span>
        <PlainButton type="button" className="inline-flex items-center gap-1 rounded border border-border bg-background px-1.5 py-0.5 hover:bg-muted" onClick={() => void check()}><RefreshCw className="h-3 w-3" />{tx("立即重试", "Retry now")}</PlainButton>
      </> : <span>{tx("已重新连上面板", "Reconnected to the panel")}</span>}
    </div>
  );
}
