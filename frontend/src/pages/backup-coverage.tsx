// The backup center's 3-2-1 check: for each policy, how many copies of its
// newest backup exist, on what storage and whether one is offsite, with a
// one-click way to add a local-only policy to an offsite target.
import { ErrorNotice } from "@/components/error-notice";
import "@/i18n/pages/backup-coverage";
import { useState } from "react";
import { CloudUpload, Loader2, ShieldAlert } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Select } from "@/components/ui/select";
import { useToast } from "@/components/ui/toast";
import { formatTimestamp } from "@/lib/formatters";

export type Coverage = { policyId: string; name: string; source?: { hostId?: string }; artifactId?: string; copies: number; media: string[]; offsite: boolean; offsiteAt?: string; pending: number; targets: string[]; state: "ok" | "stale" | "local" | "none" };
type Target = { id: string; name: string; kind: string; scope: string };
type Report = { items: Coverage[]; targets: Target[]; ok: number; local: number };

const tone: Record<string, "success" | "warning" | "danger" | "secondary"> = { ok: "success", stale: "warning", local: "danger", none: "secondary" };

/** Whether a policy can be added to an offsite target from this card. */
export function needsOffsite(item: Coverage): boolean {
  return item.state === "local" || (item.state === "stale" && item.pending === 0 && item.targets.length === 0);
}

export function BackupCoverageCard({ refresh, onStorage }: { refresh?: number; onStorage: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [tick, setTick] = useState(0);
  const [busy, setBusy] = useState("");
  const [picked, setPicked] = useState<Record<string, string>>({});
  const query = useV8Query((signal) => v8Api.call<Report>("GET", "/api/v8/backups/coverage", undefined, { signal }), [refresh, tick], { passSignal: true, dedupKey: "backup-coverage" });
  const report = query.data;
  const items = report?.items || [];
  const targets = report?.targets || [];
  if (!query.loading && !query.error && !items.length) return null;

  const add = async (item: Coverage) => {
    const targetId = picked[item.policyId] || targets[0]?.id;
    if (!targetId) return;
    setBusy(item.policyId);
    try {
      const response = await v8Api.call<{ target: Target; copy?: { id: string } }>("POST", `/api/v8/backups/policies/${encodeURIComponent(item.policyId)}/offsite`, { targetId });
      toast(t("backupCoverage.added"), response.copy ? t("backupCoverage.addedCopy", { target: response.target.name }) : t("backupCoverage.addedNoCopy", { target: response.target.name }));
      setTick((value) => value + 1);
    } catch (error) {
      toast(t("backupCoverage.failed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          <ShieldAlert className="h-4 w-4 text-primary" />
          {t("backupCoverage.title")}
          {report && <Badge variant={report.local > 0 ? "danger" : "success"}>{t("backupCoverage.summary", { ok: report.ok, local: report.local })}</Badge>}
        </CardTitle>
        <CardDescription>{t("backupCoverage.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {query.error && <ErrorNotice error={query.error} onRetry={query.reload} compact />}
        {query.loading && !items.length && <p className="text-sm text-muted-foreground"><Loader2 className="mr-1 inline h-3 w-3 animate-spin" />{t("backupCoverage.loading")}</p>}
        {items.some(needsOffsite) && !targets.length && (
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-dashed p-3 text-sm">
            <span className="text-muted-foreground">{t("backupCoverage.noTargets")}</span>
            <Button size="sm" variant="outline" onClick={onStorage}>{t("backupCoverage.goStorage")}</Button>
          </div>
        )}
        {items.map((item) => (
          <div key={item.policyId} className={`flex flex-col gap-2 rounded-lg border p-3 md:flex-row md:items-center md:justify-between ${item.state === "local" ? "border-destructive/40 bg-destructive/5" : ""}`}>
            <div className="min-w-0 space-y-1">
              <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{item.name}<Badge variant={tone[item.state] || "secondary"}>{t(`backupCoverage.states.${item.state}`)}</Badge></p>
              {item.state !== "none" && (
                <p className="text-xs text-muted-foreground">
                  {t("backupCoverage.copies", { n: item.copies })}
                  {" · "}{t("backupCoverage.media", { n: item.media.length, names: item.media.map((kind) => t(`backupCoverage.mediaNames.${kind}`)).join(" / ") })}
                  {item.offsiteAt && <>{" · "}{t("backupCoverage.offsiteAt", { at: formatTimestamp(item.offsiteAt) })}</>}
                  {item.pending > 0 && <>{" · "}{t("backupCoverage.pending", { n: item.pending })}</>}
                </p>
              )}
              <p className="text-xs text-muted-foreground">{item.targets.length ? t("backupCoverage.targets", { names: item.targets.join(" / ") }) : t("backupCoverage.noTarget")}</p>
            </div>
            {needsOffsite(item) && targets.length > 0 && (
              <div className="flex shrink-0 items-center gap-2">
                {targets.length > 1 && (
                  <Select aria-label={t("backupCoverage.pickTarget")} className="w-40" value={picked[item.policyId] || targets[0].id} onChange={(event) => setPicked((value) => ({ ...value, [item.policyId]: event.target.value }))}>
                    {targets.map((target) => <option key={target.id} value={target.id}>{target.name}</option>)}
                  </Select>
                )}
                <Button size="sm" disabled={Boolean(busy)} title={targets.some((target) => target.scope === "manual") ? t("backupCoverage.manualHint") : undefined} onClick={() => void add(item)}>
                  {busy === item.policyId ? <Loader2 className="mr-1 h-4 w-4 animate-spin" /> : <CloudUpload className="mr-1 h-4 w-4" />}
                  {busy === item.policyId ? t("backupCoverage.adding") : targets.length === 1 ? `${t("backupCoverage.add")} · ${targets[0].name}` : t("backupCoverage.add")}
                </Button>
              </div>
            )}
          </div>
        ))}
      </CardContent>
    </Card>
  );
}
