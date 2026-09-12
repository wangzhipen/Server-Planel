import { AlertTriangle, RefreshCw } from "lucide-react";
import { useV8Query } from "@/hooks/use-v8-query";
import { compareRuntimeContract, getRuntimeManifest } from "@/api/runtime";
import { Button } from "@/components/ui/button";
import { useI18n } from "@/i18n";

export function RuntimeContractBanner() {
  const { t } = useI18n();
  const runtime = useV8Query(getRuntimeManifest, []);
  const state = runtime.data ? compareRuntimeContract(runtime.data) : undefined;
  if (runtime.loading) return null;

  if (runtime.error || !state) {
    return <details className="mb-3 max-w-full min-w-0 overflow-hidden rounded-lg border border-amber-200/70 bg-amber-50/70 text-amber-800 dark:border-amber-900/70 dark:bg-amber-950/30 dark:text-amber-200" data-ai-avoid-ai><summary className="flex cursor-pointer list-none items-center justify-between gap-3 px-3 py-2 outline-none focus-visible:ring-2 focus-visible:ring-primary/30"><span className="flex min-w-0 items-center gap-2"><AlertTriangle className="h-3.5 w-3.5 shrink-0" /><span className="truncate text-xs font-medium">{t("runtime.inconsistent")}</span></span><span className="shrink-0 text-[11px] font-medium">{t("runtime.viewDetails")}</span></summary><div className="border-t border-current/10 px-3 py-2 text-[11px] opacity-80">{t("runtime.backendVersion")}: {runtime.data?.version || "—"} · {t("runtime.frontend")}: <span className="font-mono">{runtime.data?.builtFrontendHash || "—"}</span> · {t("runtime.contractHash")}: <span className="font-mono">{runtime.data?.v8ContractHash || runtime.data?.apiContractHash || "—"}</span><div className="mt-1 flex items-center justify-between gap-2"><span>{t("runtime.runtime")}: {runtime.data?.panelScheme || "—"}</span><Button variant="ghost" size="sm" className="h-7 px-2 text-xs" onClick={runtime.reload}><RefreshCw className="h-3 w-3" />{t("runtime.retry")}</Button></div></div></details>;
  }

  if (state.status !== "mismatch") return null;
  return (
    <details className="mb-3 max-w-full min-w-0 overflow-hidden rounded-lg border border-red-200/70 bg-red-50/70 text-red-800 dark:border-red-900/70 dark:bg-red-950/30 dark:text-red-200" data-ai-avoid-ai>
      <summary className="flex cursor-pointer list-none items-center justify-between gap-3 px-3 py-2 outline-none focus-visible:ring-2 focus-visible:ring-primary/30"><span className="flex min-w-0 items-center gap-2"><AlertTriangle className="h-3.5 w-3.5 shrink-0" /><span className="truncate text-xs font-medium">{t("runtime.inconsistent")}</span></span><span className="shrink-0 text-[11px] font-medium">{t("runtime.viewDetails")}</span></summary>
      <div className="border-t border-current/10 px-3 py-2 text-[11px] opacity-80">{t("runtime.backendVersion")}: {runtime.data?.version || "—"} · {t("runtime.frontend")}: <span className="font-mono">{state.frontendHash}</span> · {t("runtime.contractHash")}: <span className="font-mono">{state.backendHash}</span><div className="mt-1">{t("runtime.runtime")}: {runtime.data?.panelScheme || "—"}</div></div>
    </details>
  );
}
