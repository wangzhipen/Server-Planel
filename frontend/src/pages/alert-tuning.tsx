// Escalation levels beyond the first (autopilot settings) and the
// noisiest-rules card with suggested thresholds (alert statistics).
import "@/i18n/pages/alert-tuning";
import { statusText } from "@/i18n/status";
import { useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { useConfirm } from "@/components/confirm-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { useToast } from "@/components/ui/toast";

export type EscalationLevel = { minutes: number; channels: string[] };
type Channel = { id: string; name: string };

/** Whether each level comes later than the one before (the first level at first). */
export function levelsInOrder(first: number, levels: EscalationLevel[]) {
  let previous = first;
  return levels.map((level) => {
    const ok = level.minutes > previous;
    previous = Math.max(previous, level.minutes);
    return ok;
  });
}

export function EscalationLevels({ first, levels, channels, disabled, onChange }: { first: number; levels: EscalationLevel[]; channels: Channel[]; disabled?: boolean; onChange: (levels: EscalationLevel[]) => void }) {
  const { t } = useI18n();
  const ordered = levelsInOrder(first, levels);
  const set = (index: number, patch: Partial<EscalationLevel>) => onChange(levels.map((level, i) => (i === index ? { ...level, ...patch } : level)));
  return (
    <div className="space-y-2 rounded-lg border p-3">
      <p className="text-sm font-medium">{t("alertTuning.levels.title")}</p>
      <p className="text-xs text-muted-foreground">{t("alertTuning.levels.hint")}</p>
      {levels.map((level, index) => (
        <div key={index} className="space-y-1.5 rounded-md border border-dashed p-2">
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <Badge variant="outline">{t("alertTuning.levels.level", { n: index + 2 })}</Badge>
            {t("alertTuning.levels.after")}
            <Input type="number" min={6} max={2880} className="h-8 w-20" value={level.minutes} disabled={disabled} onChange={(event) => set(index, { minutes: Number(event.target.value) })} aria-label={t("alertTuning.levels.minutes")} />
            {t("alertTuning.levels.minutes")}
            <Button type="button" size="sm" variant="ghost" className="ml-auto" disabled={disabled} aria-label={t("alertTuning.levels.remove")} onClick={() => onChange(levels.filter((_, i) => i !== index))}><Trash2 className="h-4 w-4" /></Button>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-xs text-muted-foreground">{t("alertTuning.levels.to")}</span>
            {channels.map((channel) => (
              <label key={channel.id} className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm">
                <Checkbox disabled={disabled} checked={level.channels.includes(channel.id)} onChange={(event) => set(index, { channels: event.target.checked ? [...level.channels, channel.id] : level.channels.filter((id) => id !== channel.id) })} />
                {channel.name}
              </label>
            ))}
          </div>
          {!ordered[index] ? <p className="text-xs text-warning">{t("alertTuning.levels.order")}</p> : null}
          {!level.channels.length ? <p className="text-xs text-warning">{t("alertTuning.levels.noChannel")}</p> : null}
        </div>
      ))}
      {levels.length < 2 ? (
        <Button type="button" size="sm" variant="outline" disabled={disabled} onClick={() => onChange([...levels, { minutes: Math.max(first, levels.at(-1)?.minutes || 0) + 30, channels: [] }])}><Plus className="h-4 w-4" />{t("alertTuning.levels.add")}</Button>
      ) : null}
    </div>
  );
}

type Suggestion = { kind: "threshold" | "duration"; threshold: number; durationSeconds: number; p95?: number; avoided: number };
type RuleFatigue = { ruleId: string; ruleName: string; hostId?: string; metric: string; operator: string; severity: string; threshold: number; durationSeconds: number; firings: number; brief: number; acknowledged: number; averageMinutes: number; hosts: string[]; suggestion?: Suggestion };

/** The change a suggestion makes, in words. */
export function describeSuggestion(item: RuleFatigue, t: (key: string, values?: Record<string, string | number>) => string) {
  const suggestion = item.suggestion;
  if (!suggestion) return "";
  return suggestion.kind === "threshold"
    ? t("alertTuning.fatigue.threshold", { from: item.threshold, to: suggestion.threshold, p95: suggestion.p95 ?? "—" })
    : t("alertTuning.fatigue.durationChange", { from: item.durationSeconds, to: suggestion.durationSeconds });
}

export function FatigueCard({ hostName, refresh = 0 }: { hostName: (id?: string) => string; refresh?: number }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [busy, setBusy] = useState("");
  const result = useV8Query((signal) => v8Api.call<{ items: RuleFatigue[]; days?: number }>("GET", "/api/v8/alert-center/fatigue", undefined, { signal }), [refresh], { passSignal: true, dedupKey: "alert-fatigue" });
  const days = result.data?.days || 30;
  const items = result.data?.items || [];
  if (result.error) return null; // not an administrator, or no rules

  async function apply(item: RuleFatigue) {
    const change = describeSuggestion(item, t);
    const ok = await confirm(t("alertTuning.fatigue.applyConfirm", { rule: item.ruleName, change }), { confirmLabel: t("alertTuning.fatigue.apply") });
    if (!ok) return;
    setBusy(item.ruleId);
    try {
      await v8Api.call("POST", "/api/v8/alert-center/fatigue/apply", { ruleId: item.ruleId });
      toast(t("alertTuning.fatigue.applied"), item.ruleName);
      result.reload();
    } catch (error) {
      toast(t("core.operationFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">{t("alertTuning.fatigue.title")}</CardTitle>
        <CardDescription>{t("alertTuning.fatigue.description", { days })}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-2">
        {result.data && !items.length ? <p className="text-sm text-muted-foreground">{t("alertTuning.fatigue.empty", { days })}</p> : null}
        {items.map((item) => {
          const ackRate = item.firings ? Math.round((item.acknowledged / item.firings) * 100) : 0;
          const rarely = item.acknowledged * 4 < item.firings;
          return (
            <div key={item.ruleId} className="space-y-1.5 rounded-lg border p-3">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{item.ruleName}</span>
                <Badge variant={item.severity === "critical" ? "danger" : "warning"}>{statusText(item.severity, t)}</Badge>
                <span className="text-xs text-muted-foreground">{item.metric} {item.operator} {item.threshold} · {item.hostId ? hostName(item.hostId) : item.hosts.length > 1 ? t("alertTuning.fatigue.hosts", { n: item.hosts.length }) : hostName(item.hosts[0])}</span>
              </div>
              <div className="flex flex-wrap gap-x-5 gap-y-1 text-sm">
                <span>{t("alertTuning.fatigue.firings")} <b>{item.firings}</b></span>
                <span>{t("alertTuning.fatigue.duration")} <b>{t("alertTuning.fatigue.minutes", { n: item.averageMinutes })}</b></span>
                <span>{t("alertTuning.fatigue.acked")} <b>{ackRate}%</b></span>
              </div>
              {item.suggestion ? (
                <div className="flex flex-wrap items-center gap-2 rounded-md bg-muted/50 p-2 text-sm">
                  <div className="min-w-0 flex-1 basis-64">
                    <p>{t("alertTuning.fatigue.suggestion")}：{describeSuggestion(item, t)}</p>
                    <p className="text-xs text-muted-foreground">{t("alertTuning.fatigue.avoided", { n: item.suggestion.avoided, total: item.firings })}</p>
                  </div>
                  <Button size="sm" onClick={() => void apply(item)} disabled={Boolean(busy)}>{t("alertTuning.fatigue.apply")}</Button>
                </div>
              ) : (
                <p className="text-xs text-muted-foreground">{rarely ? t("alertTuning.fatigue.noSuggestion") : t("alertTuning.fatigue.acknowledgedEnough")}</p>
              )}
            </div>
          );
        })}
      </CardContent>
      {confirmDialog}
    </Card>
  );
}
