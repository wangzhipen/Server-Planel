import { useEffect, useMemo, useState } from "react";
import { Activity, AlertTriangle, CheckCircle2, Cloud, ExternalLink, Globe, Radio, RefreshCw, Search, Server, XCircle } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { TabBar, TabBarItem } from "@/components/ui/tab-bar";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useI18n } from "@/i18n";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import "@/i18n/pages/market-enhancements";

export type MarketSourceProbe = {
  id: string;
  host: string;
  name: string;
  nameEn: string;
  category: "mirror" | "upstream" | "registry";
  probeUrl: string;
  status: "ok" | "slow" | "unreachable";
  downloadable: boolean;
  httpStatus: number;
  latencyMs: number;
  checkedAt: string;
  error?: string;
  apps?: string[];
  appNames?: string[];
  appCount: number;
  hostReachable?: boolean;
};

export type MarketSourceSummary = {
  total: number;
  ok: number;
  slow: number;
  unreachable: number;
  avgLatencyMs: number;
};

export type MarketSourcesData = {
  sources: MarketSourceProbe[];
  summary: MarketSourceSummary;
  checkedAt?: string;
  hostId?: string;
};

type SourceFilter = "all" | "mirror" | "registry" | "upstream" | "issues";

export function MarketSourceMonitor({
  hostId,
  data,
  loading,
  error,
  onRefresh,
}: {
  hostId?: string;
  data?: MarketSourcesData;
  loading: boolean;
  error?: unknown;
  onRefresh: (force?: boolean) => Promise<void>;
}) {
  const { t, language } = useI18n();
  const en = language === "en-US";
  const [filter, setFilter] = useState<SourceFilter>("all");
  const [query, setQuery] = useState("");
  const [autoRefresh, setAutoRefresh] = useState(true);
  const [probing, setProbing] = useState(false);

  async function handleProbeNow() {
    setProbing(true);
    try {
      await onRefresh(true);
    } finally {
      setProbing(false);
    }
  }

  useEffect(() => {
    if (!autoRefresh) return;
    const timer = window.setInterval(() => {
      void v8Api.listMarketSources({ query: { refresh: "1", ...(hostId ? { hostId } : {}) } }).then(() => onRefresh(false)).catch(() => undefined);
    }, 30000);
    return () => window.clearInterval(timer);
  }, [autoRefresh, hostId, onRefresh]);

  const sources = data?.sources || [];
  const summary: MarketSourceSummary = data?.summary || { total: 0, ok: 0, slow: 0, unreachable: 0, avgLatencyMs: 0 };

  const counts = useMemo(() => {
    const map = { all: sources.length, mirror: 0, registry: 0, upstream: 0, issues: 0 };
    for (const s of sources) {
      if (s.category === "mirror") map.mirror++;
      else if (s.category === "registry") map.registry++;
      else map.upstream++;
      if (s.status !== "ok") map.issues++;
    }
    return map;
  }, [sources]);

  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    return sources.filter((item) => {
      if (filter === "issues" && item.status === "ok") return false;
      if (filter !== "all" && filter !== "issues" && item.category !== filter) return false;
      if (!q) return true;
      const hay = `${item.name} ${item.nameEn} ${item.host} ${item.probeUrl} ${(item.appNames || []).join(" ")} ${(item.apps || []).join(" ")}`.toLowerCase();
      return hay.includes(q);
    });
  }, [sources, filter, query]);

  const categoryLabel = (cat: string) =>
    cat === "mirror" ? t("marketExt.catMirror") : cat === "registry" ? t("marketExt.catRegistry") : t("marketExt.catUpstream");

  const statusLabel = (status: string) =>
    status === "ok" ? t("marketExt.statusOk") : status === "slow" ? t("marketExt.statusSlow") : t("marketExt.statusUnreachable");

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div>
          <p className="flex items-center gap-2 text-base font-semibold">
            <Radio className="h-4 w-4 text-primary" />
            {t("marketExt.sourceTitle")}
          </p>
          <p className="mt-0.5 text-xs text-muted-foreground">{t("marketExt.sourceSubtitle")}</p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          {data?.checkedAt && (
            <span className="text-xs text-muted-foreground">{t("marketExt.lastChecked", { time: formatTimestamp(data.checkedAt) })}</span>
          )}
          <label className="flex items-center gap-2 text-xs text-muted-foreground">
            <Checkbox checked={autoRefresh} onChange={(e) => setAutoRefresh(e.target.checked)} />
            {t("marketExt.autoRefresh")}
          </label>
          <Button size="sm" onClick={() => void handleProbeNow()} loading={probing || loading}>
            <RefreshCw className="h-3.5 w-3.5" />
            {probing ? t("marketExt.probing") : t("marketExt.probeNow")}
          </Button>
        </div>
      </div>

      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
        <Card>
          <CardContent className="flex items-center justify-between p-4">
            <div>
              <p className="text-xs text-muted-foreground">{t("marketExt.statHealthy")}</p>
              <p className="mt-1 text-2xl font-semibold text-success">{summary.ok}</p>
            </div>
            <CheckCircle2 className="h-7 w-7 text-success/70" />
          </CardContent>
        </Card>
        <Card>
          <CardContent className="flex items-center justify-between p-4">
            <div>
              <p className="text-xs text-muted-foreground">{t("marketExt.statSlow")}</p>
              <p className="mt-1 text-2xl font-semibold text-warning">{summary.slow}</p>
            </div>
            <AlertTriangle className="h-7 w-7 text-warning/70" />
          </CardContent>
        </Card>
        <Card>
          <CardContent className="flex items-center justify-between p-4">
            <div>
              <p className="text-xs text-muted-foreground">{t("marketExt.statFailed")}</p>
              <p className="mt-1 text-2xl font-semibold text-destructive">{summary.unreachable}</p>
            </div>
            <XCircle className="h-7 w-7 text-destructive/70" />
          </CardContent>
        </Card>
        <Card>
          <CardContent className="flex items-center justify-between p-4">
            <div>
              <p className="text-xs text-muted-foreground">{t("marketExt.statAvgLatency")}</p>
              <p className="mt-1 text-2xl font-semibold">{summary.avgLatencyMs ? `${summary.avgLatencyMs} ms` : "—"}</p>
            </div>
            <Activity className="h-7 w-7 text-primary/70" />
          </CardContent>
        </Card>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <div className="relative min-w-[220px] flex-1">
          <Search className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("marketExt.searchSources")}
            aria-label={t("marketExt.searchSources")}
            className="h-10 w-full rounded-lg border bg-background pl-9 pr-3 text-sm"
          />
        </div>
        <TabBar aria-label={t("marketExt.sourceTitle")}>
          {(
            [
              ["all", t("marketExt.filterAll"), counts.all],
              ["mirror", t("marketExt.filterMirror"), counts.mirror],
              ["registry", t("marketExt.filterRegistry"), counts.registry],
              ["upstream", t("marketExt.filterUpstream"), counts.upstream],
              ["issues", t("marketExt.filterIssues"), counts.issues],
            ] as const
          ).map(([id, label, count]) => (
            <TabBarItem key={id} active={filter === id} onClick={() => setFilter(id)}>
              {label}
              <span className={cn("text-micro", filter === id ? "opacity-80" : "text-muted-foreground")}>{count}</span>
            </TabBarItem>
          ))}
        </TabBar>
      </div>

      {Boolean(error) && <ErrorNotice error={error} onRetry={() => void handleProbeNow()} compact />}

      {loading && !sources.length ? (
        <Card>
          <CardContent className="space-y-3 p-4">
            <p className="text-sm text-muted-foreground">{t("marketExt.loadingSources")}</p>
            {Array.from({ length: 5 }, (_, idx) => (
              <Skeleton key={idx} className="h-10 w-full" />
            ))}
          </CardContent>
        </Card>
      ) : !visible.length ? (
        <p className="rounded-lg border border-dashed p-8 text-center text-sm text-muted-foreground">{t("marketExt.noMatchingSources")}</p>
      ) : (
        <Card>
          <CardContent className="p-0">
            <div className="overflow-x-auto">
              <Table className="min-w-[780px]">
                <TableHeader>
                  <TableRow>
                    <TableHead>{t("marketExt.colSource")}</TableHead>
                    <TableHead className="w-28">{t("marketExt.colCategory")}</TableHead>
                    <TableHead className="w-40">{t("marketExt.colStatus")}</TableHead>
                    <TableHead className="w-36">{t("marketExt.colLatency")}</TableHead>
                    <TableHead className="w-40">{t("marketExt.colHostPath")}</TableHead>
                    <TableHead>{t("marketExt.colApps")}</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {visible.map((item) => {
                    const barPct = item.downloadable ? Math.min(100, Math.max(6, Math.round((item.latencyMs / 2000) * 100))) : 100;
                    const apps = item.appNames?.length ? item.appNames : item.apps || [];
                    return (
                      <TableRow key={item.id}>
                        <TableCell>
                          <div className="min-w-0">
                            <p className="flex items-center gap-1.5 font-medium">
                              {item.category === "registry" ? (
                                <Cloud className="h-3.5 w-3.5 shrink-0 text-sky-500" />
                              ) : item.category === "mirror" ? (
                                <Server className="h-3.5 w-3.5 shrink-0 text-emerald-500" />
                              ) : (
                                <Globe className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                              )}
                              <span className="truncate">{en ? item.nameEn : item.name}</span>
                            </p>
                            <p className="mt-0.5 flex items-center gap-1.5 font-mono text-micro text-muted-foreground">
                              <span className="truncate">{item.host}</span>
                              <a
                                href={item.probeUrl}
                                target="_blank"
                                rel="noreferrer noopener"
                                className="inline-flex shrink-0 items-center text-muted-foreground hover:text-primary"
                                title={item.probeUrl}
                                aria-label={item.probeUrl}
                              >
                                <ExternalLink className="h-3 w-3" />
                              </a>
                            </p>
                          </div>
                        </TableCell>
                        <TableCell>
                          <Badge variant={item.category === "mirror" ? "secondary" : "outline"}>{categoryLabel(item.category)}</Badge>
                        </TableCell>
                        <TableCell>
                          <div className="space-y-1">
                            <div className="flex items-center gap-1.5">
                              <Badge variant={item.status === "ok" ? "success" : item.status === "slow" ? "warning" : "danger"}>
                                {statusLabel(item.status)}
                              </Badge>
                              {item.httpStatus > 0 && <span className="font-mono text-micro text-muted-foreground">{item.httpStatus}</span>}
                            </div>
                            {item.error && (
                              <p className="max-w-[200px] truncate text-micro text-destructive" title={item.error}>
                                {item.error}
                              </p>
                            )}
                          </div>
                        </TableCell>
                        <TableCell>
                          <div className="space-y-1">
                            <span className={cn("font-mono text-xs font-medium", item.status === "ok" ? "text-success" : item.status === "slow" ? "text-warning" : "text-destructive")}>
                              {item.downloadable ? `${item.latencyMs} ms` : "—"}
                            </span>
                            <div className="h-1.5 w-24 overflow-hidden rounded-full bg-muted">
                              <div
                                className={cn("h-full rounded-full", item.status === "ok" ? "bg-success" : item.status === "slow" ? "bg-warning" : "bg-destructive/60")}
                                style={{ width: `${barPct}%` }}
                              />
                            </div>
                          </div>
                        </TableCell>
                        <TableCell>
                          {item.hostReachable === true ? (
                            <Badge variant="success">{t("marketExt.hostDirect")}</Badge>
                          ) : item.hostReachable === false ? (
                            <Badge variant="warning">{t("marketExt.hostRelay")}</Badge>
                          ) : (
                            <span className="text-xs text-muted-foreground">{t("marketExt.hostUnknown")}</span>
                          )}
                        </TableCell>
                        <TableCell>
                          <div className="flex flex-wrap gap-1">
                            {apps.slice(0, 4).map((name) => (
                              <span key={name} className="rounded bg-muted px-1.5 py-0.5 text-micro text-muted-foreground">
                                {name}
                              </span>
                            ))}
                            {apps.length > 4 && (
                              <span className="rounded bg-muted/60 px-1.5 py-0.5 text-micro text-muted-foreground" title={apps.join(", ")}>
                                {t("marketExt.appsMore", { n: apps.length - 4 })}
                              </span>
                            )}
                          </div>
                        </TableCell>
                      </TableRow>
                    );
                  })}
                </TableBody>
              </Table>
            </div>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
