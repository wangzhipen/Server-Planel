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
  if (runtime.loading) return <div className="mb-6 h-11 animate-pulse rounded-xl bg-muted" />;

  if (runtime.error || !state) {
    return <div className="mb-6 flex max-w-full min-w-0 items-center justify-between gap-4 overflow-hidden rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-200"><div className="flex min-w-0 items-center gap-3"><AlertTriangle className="h-4 w-4 shrink-0" /><span className="min-w-0 break-words text-sm">{t("runtime.unavailable")}</span></div><Button variant="ghost" size="sm" onClick={runtime.reload}><RefreshCw className="h-3.5 w-3.5" />{t("runtime.retry")}</Button></div>;
  }

  const mismatch = state.status === "mismatch";
  const development = state.status === "development";
  return (
    <div className={cn("mb-6 flex max-w-full min-w-0 flex-wrap items-center justify-between gap-3 overflow-hidden rounded-xl border px-4 py-3", mismatch ? "border-red-200 bg-red-50 text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200" : "border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-200")}>
      <div className="flex min-w-0 items-center gap-3">
        {mismatch ? <AlertTriangle className="h-4 w-4 shrink-0" /> : development ? <ShieldCheck className="h-4 w-4 shrink-0" /> : <CheckCircle2 className="h-4 w-4 shrink-0" />}
        <div className="min-w-0"><p className="text-sm font-medium">{mismatch ? t("runtime.mismatch") : development ? t("runtime.development") : t("runtime.aligned")}</p><p className="mt-0.5 break-all text-xs opacity-75">{t("runtime.backend")}: {state.backendHash.slice(0, 12) || t("runtime.unavailableHash")} · {t("runtime.frontend")}: {state.frontendHash}</p></div>
      </div>
      <Badge variant={mismatch ? "danger" : "success"}>{mismatch ? t("runtime.upgrade") : t("runtime.contractOk")}</Badge>
    </div>
  );
}
