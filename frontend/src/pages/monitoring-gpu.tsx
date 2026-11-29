// What a host's GPUs are doing now, from its latest sample
// (internal/monitoring/gpu.go). The charts below it keep the history.
import "@/i18n/pages/gpu";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatBytes } from "@/lib/formatters";
import { cn } from "@/lib/utils";

export type GpuSample = { index: number; name: string; usage?: number; memoryUsedBytes: number; memoryTotalBytes: number; temperature?: number; power?: number; powerLimit?: number; fan?: number; driver?: string };

export function useGpus(hostId: string, tick: unknown) {
  const query = useV8Query(
    (signal) => v8Api.getMonitoringCurrent({ query: { hostId }, signal }).then((response) => ({ hostId, gpus: (response as { sample?: { gpus?: GpuSample[] } }).sample?.gpus || [] })),
    [hostId, tick],
    { enabled: Boolean(hostId), passSignal: true, retry: 0 },
  );
  return query.data?.hostId === hostId ? query.data.gpus : [];
}

function Meter({ label, value, text }: { label: string; value: number; text: string }) {
  const width = Math.max(0, Math.min(100, value));
  return (
    <div className="space-y-1">
      <div className="flex justify-between gap-2 text-xs"><span className="text-muted-foreground">{label}</span><span className="num">{text}</span></div>
      <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", width >= 90 ? "bg-destructive" : width >= 75 ? "bg-warning" : "bg-primary")} style={{ width: `${width}%` }} /></div>
    </div>
  );
}

export function GpuCards({ gpus }: { gpus: readonly GpuSample[] }) {
  const { t } = useI18n();
  if (!gpus.length) return null;
  return (
    <section aria-label={t("gpu.title")} className="grid gap-3 [grid-template-columns:repeat(auto-fit,minmax(min(280px,100%),1fr))]">
      {gpus.map((gpu) => {
        const facts = [
          gpu.temperature === undefined ? "" : `${t("gpu.temperature")} ${Math.round(gpu.temperature)} °C`,
          gpu.power === undefined ? "" : `${t("gpu.power")} ${Math.round(gpu.power)}${gpu.powerLimit ? ` / ${Math.round(gpu.powerLimit)}` : ""} W`,
          gpu.fan === undefined ? "" : `${t("gpu.fan")} ${Math.round(gpu.fan)}%`,
        ].filter(Boolean);
        return (
          <div key={gpu.index} className="min-w-0 space-y-2 rounded-xl border bg-card p-3">
            <div className="flex items-baseline gap-2"><span className="truncate text-sm font-medium" title={gpu.name}>GPU {gpu.index} · {gpu.name}</span>{gpu.driver ? <span className="ml-auto shrink-0 text-micro text-muted-foreground">{t("gpu.driver", { version: gpu.driver })}</span> : null}</div>
            <Meter label={t("gpu.usage")} value={gpu.usage || 0} text={gpu.usage === undefined ? "—" : `${Math.round(gpu.usage)}%`} />
            <Meter label={t("gpu.memory")} value={gpu.memoryTotalBytes ? gpu.memoryUsedBytes * 100 / gpu.memoryTotalBytes : 0} text={`${formatBytes(gpu.memoryUsedBytes)} / ${formatBytes(gpu.memoryTotalBytes)}`} />
            {facts.length > 0 && <p className="text-xs text-muted-foreground">{facts.join(" · ")}</p>}
          </div>
        );
      })}
    </section>
  );
}
