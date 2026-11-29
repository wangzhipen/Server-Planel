// Comparing a host's state at two times, and the rules that stop asking
// about changes made outside the panel (design C).
import { ErrorNotice } from "@/components/error-notice";
import { EmptyState } from "@/components/ui/states";
import { useState } from "react";
import { v8Api } from "@/api/v8";
import { useI18n } from "@/i18n";
import "@/i18n/pages/changes";
import { stateSubject } from "@/pages/change-text";
import { useV8Query } from "@/hooks/use-v8-query";
import { errorMessage } from "@/errors";
import { formatBytes, formatTimestamp } from "@/lib/formatters";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { PlainButton } from "@/components/ui/plain-button";
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Segmented } from "@/components/ui/segmented";
import { HostComparePanel } from "@/pages/host-compare";

type T = (key: string, values?: Record<string, string | number>) => string;
type Difference = { category: string; key: string; kind: "added" | "removed" | "changed"; before?: string; after?: string };
type StateDiff = { from: string; to: string; differences: Difference[]; historyFrom?: string; fingerprint: boolean };
type IgnoreRule = { id: string; category: string; pattern?: string; createdAt: string };

export { stateSubject };

export const STATE_CATEGORIES = ["config", "listen", "unit", "firewall", "container", "account", "cron"] as const;

/** Readable value of a compared entry: configuration files and cron files
 * are a digest (their size shows, never their contents); a firewall is its
 * rule count. */
export function stateValue(category: string, kind: string, value: string | undefined, t: T) {
  if (!value) return "—";
  const [digest, size] = value.split(" ");
  if (category === "config") return kind === "changed" ? t("changes.hashChanged") : size ? formatBytes(Number(size)) : value;
  if (category === "cron") return kind === "changed" ? t("changes.hashChanged") : digest.slice(0, 12);
  const rules = /rules:(\d+)/.exec(value);
  if (category === "firewall" && rules) return t("changes.ruleCount", { n: rules[1] });
  return value;
}

function hoursAgo(hours: number) {
  return new Date(Date.now() - hours * 3600_000).toISOString().replace(/\.\d+Z$/, "Z");
}

/** The "compare" dialog: the host's state at a preset time against now, or
 * against another host (O3). */
export function StateCompareDialog({ hostId, open, onOpenChange, categoryName, isAdmin = false }: { hostId: string; open: boolean; onOpenChange: (open: boolean) => void; categoryName: (category: string) => string; isAdmin?: boolean }) {
  const { t } = useI18n();
  const [mode, setMode] = useState<"time" | "host">("time");
  const [preset, setPreset] = useState<"day" | "week" | "alert">("day");
  const alerts = useV8Query<{ events?: { firstAt: string }[] }>(
    (signal) => v8Api.call("GET", `/api/v8/alert-center/events?hostId=${encodeURIComponent(hostId)}&limit=1`, undefined, { signal }),
    [hostId, open],
    { passSignal: true, enabled: open, dedupKey: `state-compare-alert:${hostId}` },
  );
  const lastAlert = alerts.data?.events?.[0]?.firstAt;
  const from = preset === "week" ? hoursAgo(24 * 7) : preset === "alert" && lastAlert ? new Date(new Date(lastAlert).getTime() - 60_000).toISOString().replace(/\.\d+Z$/, "Z") : hoursAgo(24);
  const diff = useV8Query<StateDiff>(
    (signal) => v8Api.call("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/state-diff?from=${encodeURIComponent(from)}`, undefined, { signal }),
    [hostId, from, open],
    { passSignal: true, enabled: open && mode === "time", dedupKey: `state-diff:${hostId}:${from}` },
  );
  const rows = diff.data?.differences || [];
  const presets: Array<["day" | "week" | "alert", boolean]> = [["day", true], ["week", true], ["alert", Boolean(lastAlert)]];
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl">
        <DialogHeader>
          <DialogTitle>{mode === "host" ? t("changes.hostCompareTitle") : t("changes.compareTitle")}</DialogTitle>
          <DialogDescription>{mode === "host" ? t("changes.alignHint") : t("changes.compareHint")}</DialogDescription>
        </DialogHeader>
        <DialogBody className="space-y-3">
          <Segmented label={t("changes.compare")} value={mode} onValueChange={setMode} options={[{ value: "time", label: t("changes.modeTime") }, { value: "host", label: t("changes.modeHost") }]} />
          {mode === "host" ? <HostComparePanel hostId={hostId} isAdmin={isAdmin} categoryName={categoryName} /> : <>
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <span className="text-muted-foreground">{t("changes.from")}</span>
            {presets.map(([value, enabled]) => (
              <Button key={value} size="sm" variant={preset === value ? "default" : "outline"} disabled={!enabled} disabledReason={enabled ? undefined : t("changes.noAlert")} onClick={() => setPreset(value)}>{t(`changes.preset_${value}`)}</Button>
            ))}
            <span className="num ml-auto text-xs text-muted-foreground">{formatTimestamp(from)} → {formatTimestamp(diff.data?.to || new Date().toISOString())}</span>
          </div>
          {diff.data && !diff.data.fingerprint && <p role="note" className="rounded-lg bg-warning/10 px-3 py-2 text-xs text-warning">{t("changes.oldAgent")}</p>}
          {diff.data?.historyFrom && new Date(diff.data.historyFrom) > new Date(from) && <p role="note" className="text-xs text-muted-foreground">{t("changes.historyFrom", { at: formatTimestamp(diff.data.historyFrom) })}</p>}
          {diff.error ? <ErrorNotice error={diff.error} onRetry={diff.reload} compact /> : diff.loading && !diff.data ? <div className="h-24 animate-pulse rounded-lg bg-muted/60" /> : !rows.length ? (
            <EmptyState title={t("changes.noDifference")} className="py-6" />
          ) : (
            <ul className="divide-y divide-border/60 text-sm">
              {rows.map((row) => (
                <li key={`${row.category}:${row.key}`} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 py-2">
                  <Badge variant={row.kind === "removed" ? "danger" : row.kind === "added" ? "success" : "warning"}>{t(`changes.kind_${row.kind}`)}</Badge>
                  <span className="text-xs text-muted-foreground">{categoryName(row.category)}</span>
                  <span className="min-w-0 break-all font-medium">{stateSubject(row.category, row.key, t)}</span>
                  <span className="basis-full break-all pl-1 text-xs text-muted-foreground">{row.kind === "changed" ? `${stateValue(row.category, "before", row.before, t)} → ${stateValue(row.category, row.kind, row.after, t)}` : stateValue(row.category, row.kind, row.after || row.before, t)}</span>
                </li>
              ))}
            </ul>
          )}
          </>}
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

/** The rules that stop asking about outside changes on this host. */
export function ChangeIgnoreRules({ hostId, version, categoryName }: { hostId: string; version: number; categoryName: (category: string) => string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState("");
  const rules = useV8Query<{ rules?: IgnoreRule[] }>(
    (signal) => v8Api.call("GET", `/api/v8/hosts/${encodeURIComponent(hostId)}/change-ignore-rules`, undefined, { signal }),
    [hostId, version],
    { passSignal: true, dedupKey: `change-ignore-rules:${hostId}:${version}` },
  );
  const list = rules.data?.rules || [];
  if (!list.length) return null;
  const remove = async (rule: IgnoreRule) => {
    setBusy(rule.id);
    try {
      await v8Api.call("DELETE", `/api/v8/hosts/${encodeURIComponent(hostId)}/change-ignore-rules/${encodeURIComponent(rule.id)}`);
      toast(t("changes.ruleRemoved"));
      rules.reload();
    } catch (error) {
      toast(t("changes.answerFailed"), errorMessage(error, t));
    } finally {
      setBusy("");
    }
  };
  return (
    <details className="rounded-lg border border-border/70 px-3 py-2 text-sm">
      <summary className="cursor-pointer text-xs text-muted-foreground">{t("changes.rules", { n: list.length })}</summary>
      <p className="mt-1 text-xs text-muted-foreground">{t("changes.rulesHint")}</p>
      <ul className="mt-1 divide-y divide-border/60">
        {list.map((rule) => (
          <li key={rule.id} className="flex items-center gap-2 py-1.5">
            <span className="text-xs text-muted-foreground">{categoryName(rule.category)}</span>
            <span className="min-w-0 flex-1 truncate font-mono text-xs">{rule.pattern || t("changes.ruleAny")}</span>
            <PlainButton type="button" disabled={busy === rule.id} className="text-xs text-destructive hover:underline disabled:opacity-50" onClick={() => void remove(rule)}>{t("changes.removeRule")}</PlainButton>
          </li>
        ))}
      </ul>
    </details>
  );
}
