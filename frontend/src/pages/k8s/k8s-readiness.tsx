import "@/i18n/pages/k8s-delivery";
import { useState } from "react";
import { AlertTriangle, CheckCircle2, ChevronDown, CircleDashed, RefreshCw } from "lucide-react";

import { v8Api } from "@/api/v8";
import { appPath } from "@/app/routes";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { PlainButton } from "@/components/ui/plain-button";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { pickLanguage, useI18n } from "@/i18n";
import { cn } from "@/lib/utils";
import type { K8sCluster } from "./k8s-format";

export type ReadinessFix = { kind: "addon" | "section" | "registry"; addon?: string; section?: string; zh: string; en: string; admin: boolean };
export type ReadinessItem = { id: string; zh: string; en: string; optional?: boolean; state: "ready" | "missing" | "broken"; detailZh: string; detailEn: string; fix?: ReadinessFix };
export type Readiness = { items: ReadinessItem[]; ready: number; required: number; checkedAt: string };

export function useReadiness(clusterId: string) {
  return useV8Query(`k8s-readiness:${clusterId}`, async (signal) => (await v8Api.call<{ readiness: Readiness }>("GET", `/api/v8/k8s/clusters/${encodeURIComponent(clusterId)}/readiness`, undefined, { signal })).readiness,
    [clusterId], { timeoutMs: 30_000, staleWhileRevalidate: true });
}

const stateTone = { ready: "success", missing: "warning", broken: "danger" } as const;

function StateIcon({ state }: { state: ReadinessItem["state"] }) {
  if (state === "ready") return <CheckCircle2 className="h-4 w-4 shrink-0 text-success" />;
  if (state === "broken") return <AlertTriangle className="h-4 w-4 shrink-0 text-destructive" />;
  return <CircleDashed className="h-4 w-4 shrink-0 text-warning" />;
}

/** The button an item offers: install an add-on, open a section, or install the registry. */
function FixButton({ cluster, fix, admin, onDone }: { cluster: K8sCluster; fix: ReadinessFix; admin: boolean; onDone: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState(false);
  const label = pickLanguage(fix.zh, fix.en);
  if (fix.admin && !admin) return <span className="text-xs text-muted-foreground">{t("k8sDelivery.readiness.adminOnly")}</span>;
  if (fix.kind === "section") {
    return <a className="text-xs font-medium text-primary hover:underline" href={appPath(`/k8s/${encodeURIComponent(cluster.id)}/${fix.section}`)}>{label}</a>;
  }
  const run = async () => {
    setBusy(true);
    try {
      if (fix.kind === "addon") await v8Api.runK8sAddon(cluster.id, { addon: fix.addon || "" });
      else await v8Api.call("POST", `/api/v8/k8s/clusters/${encodeURIComponent(cluster.id)}/builds/registry`, { install: true });
      toast(t("k8sDelivery.readiness.started", { name: label }));
      onDone();
    } catch (reason) {
      toast(errorMessage(reason, t));
    } finally {
      setBusy(false);
    }
  };
  return <Button size="sm" variant="outline" className="h-7 px-2 text-xs" disabled={busy} onClick={run}>{label}</Button>;
}

function ItemRow({ cluster, item, admin, onDone }: { cluster: K8sCluster; item: ReadinessItem; admin: boolean; onDone: () => void }) {
  const { t } = useI18n();
  return (
    <li className="flex items-start gap-2 py-2">
      <StateIcon state={item.state} />
      <div className="min-w-0 flex-1 space-y-0.5">
        <div className="flex flex-wrap items-center gap-1.5 text-sm font-medium">
          {pickLanguage(item.zh, item.en)}
          {item.optional && <Badge variant="secondary">{t("k8sDelivery.readiness.optional")}</Badge>}
          <Badge variant={stateTone[item.state]}>{t(`k8sDelivery.readiness.states.${item.state}`)}</Badge>
        </div>
        <p className="break-words text-xs text-muted-foreground">{pickLanguage(item.detailZh, item.detailEn)}</p>
      </div>
      {item.state !== "ready" && item.fix && <div className="shrink-0 pt-0.5"><FixButton cluster={cluster} fix={item.fix} admin={admin} onDone={onDone} /></div>}
    </li>
  );
}

/** The seven readiness items as a card (the delivery section). */
export function ReadinessCard({ cluster, admin }: { cluster: K8sCluster; admin: boolean }) {
  const { t } = useI18n();
  const readiness = useReadiness(cluster.id);
  const data = readiness.data;
  return (
    <Card>
      <CardContent className="space-y-2 p-4">
        <div className="flex flex-wrap items-center gap-2">
          <h3 className="text-base font-semibold">{t("k8sDelivery.readiness.title")}</h3>
          {data && <Badge variant={data.ready === data.required ? "success" : "warning"}>{t("k8sDelivery.readiness.summary", { ready: data.ready, required: data.required })}</Badge>}
          <Button size="sm" variant="ghost" className="ml-auto" onClick={readiness.reload} disabled={readiness.loading} aria-label={t("k8sDelivery.readiness.recheck")}>
            <RefreshCw className={cn("h-4 w-4", readiness.loading && "animate-spin")} />
          </Button>
        </div>
        {readiness.error && !data && <p className="text-sm text-destructive">{errorMessage(readiness.error, t)}</p>}
        {data && (
          <ul className="divide-y">
            {data.items.map((item) => <ItemRow key={item.id} cluster={cluster} item={item} admin={admin} onDone={readiness.reload} />)}
          </ul>
        )}
        {data && <p className="text-micro text-muted-foreground">{t("k8sDelivery.readiness.checked", { time: new Date(data.checkedAt).toLocaleTimeString() })}</p>}
      </CardContent>
    </Card>
  );
}

/** One line at the top of the create wizard; opens to the full list. */
export function ReadinessStrip({ cluster, admin }: { cluster: K8sCluster; admin: boolean }) {
  const { t } = useI18n();
  const readiness = useReadiness(cluster.id);
  const [open, setOpen] = useState(false);
  const data = readiness.data;
  if (!data) return null;
  const missing = data.items.filter((item) => !item.optional && item.state !== "ready");
  const ok = missing.length === 0;
  return (
    <div className={cn("rounded-md border px-3 py-2 text-sm", ok ? "border-success/30 bg-success/5" : "border-warning/40 bg-warning/5")}>
      <PlainButton type="button" className="flex w-full items-center gap-2 text-left" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
        {ok ? <CheckCircle2 className="h-4 w-4 shrink-0 text-success" /> : <AlertTriangle className="h-4 w-4 shrink-0 text-warning" />}
        <span className="font-medium">{t("k8sDelivery.readiness.strip", { ready: data.ready, required: data.required })}</span>
        <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
          {ok ? t("k8sDelivery.readiness.allReady") : t("k8sDelivery.readiness.stripMissing", { items: missing.map((item) => pickLanguage(item.zh, item.en)).join(" · ") })}
        </span>
        <ChevronDown className={cn("h-4 w-4 shrink-0 text-muted-foreground transition-transform", open && "rotate-180")} />
      </PlainButton>
      {open && (
        <ul className="mt-1 divide-y">
          {data.items.map((item) => <ItemRow key={item.id} cluster={cluster} item={item} admin={admin} onDone={readiness.reload} />)}
        </ul>
      )}
    </div>
  );
}
