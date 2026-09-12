import { AlertTriangle, CheckCircle2, RefreshCw, ShieldCheck } from "lucide-react";
import { useV8Query } from "@/hooks/use-v8-query";
import { compareRuntimeContract, getRuntimeManifest } from "@/api/runtime";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { useI18n } from "@/i18n";

export function RuntimeContractBanner() {
  const { t } = useI18n();
  const runtime = useV8Query(getRuntimeManifest, []);
  const state = runtime.data ? compareRuntimeContract(runtime.data) : undefined;
  if (runtime.loading) return <div className="mb-3 h-8 animate-pulse rounded-lg bg-muted" data-ai-avoid-ai />;

  if (runtime.error || !state) {
    return <div className="mb-3 flex max-w-full min-w-0 items-center justify-between gap-3 overflow-hidden rounded-lg border border-amber-200/70 bg-amber-50/70 px-3 py-2 text-amber-800 dark:border-amber-900/70 dark:bg-amber-950/30 dark:text-amber-200" data-ai-avoid-ai><div className="flex min-w-0 items-center gap-2"><AlertTriangle className="h-3.5 w-3.5 shrink-0" /><span className="min-w-0 truncate text-xs">{t("runtime.unavailable")}</span></div><Button variant="ghost" size="sm" className="h-7 shrink-0 px-2 text-xs" onClick={runtime.reload}><RefreshCw className="h-3 w-3" />{t("runtime.retry")}</Button></div>;
  }

  const mismatch = state.status === "mismatch";
  const development = state.status === "development";
  return (
    <details className={cn("group mb-3 max-w-full min-w-0 overflow-hidden rounded-lg border", mismatch ? "border-red-200/70 bg-red-50/70 text-red-800 dark:border-red-900/70 dark:bg-red-950/30 dark:text-red-200" : "border-emerald-200/70 bg-emerald-50/60 text-emerald-800 dark:border-emerald-900/70 dark:bg-emerald-950/25 dark:text-emerald-200")} data-ai-avoid-ai>
      <summary className="flex cursor-pointer list-none items-center justify-between gap-3 px-3 py-2 outline-none focus-visible:ring-2 focus-visible:ring-primary/30">
        <span className="flex min-w-0 items-center gap-2">{mismatch ? <AlertTriangle className="h-3.5 w-3.5 shrink-0" /> : development ? <ShieldCheck className="h-3.5 w-3.5 shrink-0" /> : <CheckCircle2 className="h-3.5 w-3.5 shrink-0" />}<span className="truncate text-xs font-medium">{mismatch ? t("runtime.mismatch") : development ? t("runtime.development") : t("runtime.aligned")}</span></span>
        <Badge variant={mismatch ? "danger" : "success"} className="shrink-0 px-2 py-0 text-[11px]">{mismatch ? t("runtime.upgrade") : t("runtime.contractOk")}</Badge>
      </summary>
      <div className="border-t border-current/10 px-3 py-2 text-[11px] opacity-75">{t("runtime.backend")}: <span className="font-mono">{state.backendHash.slice(0, 12) || t("runtime.unavailableHash")}</span> · {t("runtime.frontend")}: <span className="font-mono">{state.frontendHash}</span></div>
    </details>
  );
}
