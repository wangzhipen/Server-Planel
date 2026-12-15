import { useState } from "react";
import { Flame, RefreshCw } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { ErrorNotice } from "@/components/error-notice";
import { LoadingState } from "@/components/ui/states";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { PlainButton } from "@/components/ui/plain-button";
import { useV8Query } from "@/hooks/use-v8-query";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { appPath } from "@/app/routes";
import { openAppPath } from "@/lib/app-navigate";
import { auditActionName } from "@/pages/audit-describe";
import "@/i18n/pages/error-hotspots";

export type ErrorHotspot = {
  action: string;
  target: string;
  reason: string;
  count: number;
  hosts?: string[];
  users?: string[];
  first: string;
  last: string;
  background: boolean;
};
export type ErrorHotspots = { days: number; failed: number; kinds: number; partial: boolean; items: ErrorHotspot[]; computed: string };

const RANGES = [1, 7, 30] as const;

/** What a hotspot is about: the action in words, and the target when it says more. */
export function hotspotTitle(item: Pick<ErrorHotspot, "action" | "target">) {
  const name = auditActionName(item.action);
  const target = item.target && item.target !== item.action ? item.target : "";
  return target ? `${name} · ${target}` : name;
}

/** The audit log filtered to one hotspot: its action, failures only, background included. */
export function auditLink(item: Pick<ErrorHotspot, "action">, days: number) {
  const range = days <= 1 ? "24h" : days <= 7 ? "7d" : "30d";
  return `/audit?${new URLSearchParams({ q: item.action, outcome: "failed", system: "1", range })}`;
}

export function ErrorHotspotsCard() {
  const { t } = useI18n();
  const [days, setDays] = useState<number>(7);
  const query = useV8Query(
    `error-hotspots-${days}`,
    () => v8Api.call<{ hotspots: ErrorHotspots }>("GET", `/api/v8/audit/error-hotspots?days=${days}`).then((response) => response.hotspots),
    [days],
    { retry: 0 },
  );
  const data = query.data;
  return (
    <Card data-testid="error-hotspots">
      <CardHeader>
        <CardTitle className="flex items-center gap-2"><Flame className="h-4 w-4" />{t("errorHotspots.title")}</CardTitle>
        <CardDescription>{t("errorHotspots.description")}</CardDescription>
      </CardHeader>
      <CardContent className="space-y-3 text-sm">
        <div className="flex flex-wrap items-center gap-2">
          <TabBar aria-label={t("errorHotspots.title")}>
            {RANGES.map((n) => <TabBarItem key={n} active={days === n} onClick={() => setDays(n)}>{t("errorHotspots.lastDays", { n })}</TabBarItem>)}
          </TabBar>
          <Button size="sm" variant="outline" onClick={() => query.reload()} disabled={query.loading}><RefreshCw className="h-3.5 w-3.5" />{t("errorHotspots.refresh")}</Button>
          {data ? <span className="text-xs text-muted-foreground">{t("errorHotspots.summary", { failed: data.failed, kinds: data.kinds })}</span> : null}
        </div>
        {query.error ? <ErrorNotice error={query.error} onRetry={() => query.reload()} compact /> : null}
        {query.loading && !data ? <LoadingState /> : null}
        {data?.partial ? <p className="text-xs text-warning">{t("errorHotspots.partial")}</p> : null}
        {data && data.items.length === 0 ? <p className="text-muted-foreground">{t("errorHotspots.none")}</p> : null}
        {data && data.items.length > 0 ? (
          <ul className="divide-y rounded-md border" data-testid="error-hotspots-list">
            {data.items.map((item) => (
              <li key={`${item.action}|${item.target}|${item.reason}`} className="flex gap-3 px-3 py-2">
                <span className="w-14 shrink-0 pt-0.5 text-right font-mono text-body-sm font-semibold tabular-nums">{t("errorHotspots.times", { n: item.count })}</span>
                <span className="min-w-0 flex-1 space-y-0.5">
                  <span className="flex flex-wrap items-center gap-2">
                    <span className="break-all font-medium">{hotspotTitle(item)}</span>
                    {item.background ? <Badge variant="secondary" title={t("errorHotspots.backgroundHint")}>{t("errorHotspots.background")}</Badge> : null}
                  </span>
                  <span className="block break-words text-destructive">{item.reason || t("errorHotspots.noReason")}</span>
                  <span className="flex flex-wrap gap-x-3 text-xs text-muted-foreground">
                    <span>{t("errorHotspots.span", { first: formatTimestamp(item.first), last: formatTimestamp(item.last) })}</span>
                    {item.hosts?.length ? <span>{t("errorHotspots.where", { hosts: item.hosts.join("、") })}</span> : null}
                    {item.users?.length ? <span>{t("errorHotspots.who", { users: item.users.join("、") })}</span> : null}
                    <PlainButton className="text-primary hover:underline md:min-h-0" onClick={() => openAppPath(appPath(auditLink(item, days)))}>{t("errorHotspots.openAudit")}</PlainButton>
                  </span>
                </span>
              </li>
            ))}
          </ul>
        ) : null}
      </CardContent>
    </Card>
  );
}
