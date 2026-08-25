import { AlertTriangle, CheckCircle2, RefreshCw, ShieldCheck } from "lucide-react";
import { useAsync } from "@/hooks/use-async";
import { compareRuntimeContract, getRuntimeManifest } from "@/api/runtime";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export function RuntimeContractBanner() {
  const runtime = useAsync(getRuntimeManifest, []);
  const state = runtime.data ? compareRuntimeContract(runtime.data) : undefined;
  if (runtime.loading) return <div className="mb-6 h-11 animate-pulse rounded-xl bg-muted" />;

  if (runtime.error || !state) {
    return <div className="mb-6 flex items-center justify-between gap-4 rounded-xl border border-amber-200 bg-amber-50 px-4 py-3 text-amber-800 dark:border-amber-900 dark:bg-amber-950/40 dark:text-amber-200"><div className="flex items-center gap-3"><AlertTriangle className="h-4 w-4 shrink-0" /><span className="text-sm">Runtime Contract 暂不可用，页面数据仍可按权限加载。</span></div><Button variant="ghost" size="sm" onClick={runtime.reload}><RefreshCw className="h-3.5 w-3.5" />重试</Button></div>;
  }

  const mismatch = state.status === "mismatch";
  const development = state.status === "development";
  return (
    <div className={cn("mb-6 flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3", mismatch ? "border-red-200 bg-red-50 text-red-800 dark:border-red-900 dark:bg-red-950/40 dark:text-red-200" : "border-emerald-200 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950/40 dark:text-emerald-200")}>
      <div className="flex items-center gap-3">
        {mismatch ? <AlertTriangle className="h-4 w-4 shrink-0" /> : development ? <ShieldCheck className="h-4 w-4 shrink-0" /> : <CheckCircle2 className="h-4 w-4 shrink-0" />}
        <div><p className="text-sm font-medium">{mismatch ? "Runtime Contract 不一致，请升级前端资源。" : development ? "Runtime Contract 已接入（开发 hash 模式）。" : "Runtime Contract 已对齐。"}</p><p className="mt-0.5 text-xs opacity-75">Backend V8: {state.backendHash.slice(0, 12) || "unavailable"} · Frontend: {state.frontendHash}</p></div>
      </div>
      <Badge variant={mismatch ? "danger" : "success"}>{mismatch ? "升级提示" : "Contract OK"}</Badge>
    </div>
  );
}
