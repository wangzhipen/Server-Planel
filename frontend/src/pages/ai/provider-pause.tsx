// A run waiting for its model service (AG1, internal/ai/provider_pause.go):
// when it asks again, and a way to ask now.
import { useState } from "react";
import { RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { formatElapsed } from "@/lib/ai-chat";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-provider-pause";
import { type ChatItem } from "@/pages/ai/transcript";

export function ProviderPauseLine({ item, now }: { item: ChatItem; now: number }) {
  const { t } = useI18n();
  const [asking, setAsking] = useState(false);
  const left = Math.max(0, (item.pauseUntil || now) - now);
  const runId = item.pauseRunId || "";
  async function retryNow() {
    if (!runId) return;
    setAsking(true);
    try {
      await v8Api.call("POST", `/api/v8/ai/runs/${encodeURIComponent(runId)}/retry-now`);
    } catch {
      // The pause ends by itself; nothing to report.
    } finally {
      setAsking(false);
    }
  }
  return (
    <div className="mt-1.5 flex flex-wrap items-center gap-2 rounded-md border border-warning/40 bg-warning/5 px-2.5 py-1.5 text-xs text-muted-foreground" aria-live="polite">
      <span>
        {left > 0
          ? t("aiProviderPause.waiting", { time: formatElapsed(left), n: item.pauseCount || 1 })
          : t("aiProviderPause.asking")}
      </span>
      {left > 0 && runId && (
        <Button size="sm" variant="outline" className="h-6 px-2 text-micro" disabled={asking} onClick={retryNow}>
          <RefreshCw className="h-3 w-3" />
          {t("aiProviderPause.retryNow")}
        </Button>
      )}
    </div>
  );
}
