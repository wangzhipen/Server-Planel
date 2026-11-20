import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, Boxes, CheckCircle2, ChevronRight, Container, Globe, History, Loader2, Radar, RefreshCw, ServerCog, Wrench, Hammer, Package, Rocket } from "lucide-react";

import { v8Api, type V8HostOperationRequest } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { parseExistingSites, parseWebsiteList } from "@/pages/operations-pages";
import { useV8Query } from "@/hooks/use-v8-query";
import { AskAIButton } from "@/components/ask-ai-button";
import { clip } from "@/lib/ask-ai";
import { formatTimestamp } from "@/lib/formatters";
import { errorMessage } from "@/errors";
import { useI18n, listSep } from "@/i18n";
import { cn } from "@/lib/utils";
import { PlainButton } from "@/components/ui/plain-button";
import "@/i18n/pages/blueprints";

type TimelineItem = { at: string; kind: "alert" | "resolved" | "fix" | "maintenance" | "change" | "launch"; title: string; titleEn?: string; detail?: string; level?: string; id?: string };
type ImpactItem = { kind: "site" | "probe" | "cluster" | "app" | "container"; name: string; detail?: string; state?: string; link?: string; availability?: number };

const ranges = [6, 24, 72, 168] as const;

/** HostTimeline: one host's story — what fired, what cleared, what was fixed and what changed — newest first. */
export function HostTimeline({ hostId, hostName, onNavigate }: { hostId: string; hostName: string; onNavigate: (path: string) => void }) {
  const { tx, t } = useI18n();
  const [hours, setHours] = useState<number>(24);
  const [kinds, setKinds] = useState<Set<string>>(new Set());
  const result = useV8Query<{ items?: TimelineItem[] }>((signal) => v8Api.call("GET", `/api/v8/alert-center/hosts/${encodeURIComponent(hostId)}/timeline?hours=${hours}`, undefined, { signal }), [hostId, hours], { passSignal: true, staleWhileRevalidate: true });
  const items = useMemo(() => result.data?.items || [], [result.data]);
  const shown = kinds.size ? items.filter((item) => kinds.has(item.kind === "resolved" ? "alert" : item.kind)) : items;
  const counts = useMemo(() => items.reduce<Record<string, number>>((out, item) => { const key = item.kind === "resolved" ? "alert" : item.kind; out[key] = (out[key] || 0) + 1; return out; }, {}), [items]);
  const label: Record<string, string> = { alert: tx("告警", "Alerts"), fix: tx("处置", "Fixes"), maintenance: tx("维护", "Maintenance"), change: tx("变更", "Changes"), launch: t("blueprints.storyKinds") };
  const rangeLabel = (value: number) => value < 24 ? tx("{n} 小时", "{n}h", { n: value }) : tx("{n} 天", "{n}d", { n: value / 24 });
  const prompt = () => {
    const lines = items.slice(0, 80).reverse().map((item) => `${item.at} [${item.kind}${item.level ? "/" + item.level : ""}] ${item.title}${item.detail ? " — " + item.detail : ""}`);
    return clip(tx("下面是主机「{host}」过去 {range} 的时间线（告警、恢复、处置、维护和变更，按时间先后）。请用几句话讲清楚这段时间发生了什么、有没有因果关系（比如某次变更之后开始告警），以及现在还需要我做什么。\n\n{lines}", "Here is host \"{host}\" over the last {range}: alerts, recoveries, fixes, maintenance and changes, oldest first. In a few sentences, tell me what happened, whether one thing led to another (an alert starting after a change, say) and what, if anything, I still need to do.\n\n{lines}", { host: hostName, range: rangeLabel(hours), lines: lines.join("\n") }), 6000);
  };
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <div className="flex overflow-hidden rounded-md border text-xs" role="radiogroup" aria-label={tx("时间范围", "Range")}>
          {ranges.map((value) => <PlainButton key={value} type="button" role="radio" aria-checked={hours === value} className={cn("px-2.5 py-1", hours === value ? "bg-muted font-medium" : "hover:bg-muted/50")} onClick={() => setHours(value)}>{rangeLabel(value)}</PlainButton>)}
        </div>
        {Object.keys(label).map((key) => counts[key] ? (
          <PlainButton key={key} type="button" aria-pressed={kinds.has(key)} className={cn("rounded-full border px-2.5 py-0.5 text-xs", kinds.has(key) ? "border-primary bg-primary/10 text-primary" : "hover:bg-muted/50")} onClick={() => setKinds((value) => { const next = new Set(value); if (next.has(key)) next.delete(key); else next.add(key); return next; })}>
            {label[key]} <span className="num text-muted-foreground">{counts[key]}</span>
          </PlainButton>
        ) : null)}
        {items.length > 0 && <AskAIButton className="ml-auto" hostId={hostId} label={tx("让 AI 解释这段时间", "Ask AI what happened")} prompt={prompt} />}
      </div>
      {result.loading && !result.data ? <div className="flex justify-center py-8"><Loader2 className="h-5 w-5 animate-spin text-muted-foreground" /></div>
        : result.error ? <ErrorNotice error={result.error} onRetry={result.reload} compact />
        : shown.length === 0 ? <p className="py-8 text-center text-sm text-muted-foreground">{tx("这段时间这台主机很安静：没有告警、处置或变更。", "Nothing happened on this host in this range: no alerts, fixes or changes.")}</p>
        : (
          <ol className="relative space-y-0 border-l pl-5">
            {shown.map((item, index) => <TimelineRow key={`${item.kind}-${item.id || ""}-${item.at}-${index}`} item={item} onNavigate={onNavigate} />)}
          </ol>
        )}
    </div>
  );
}

function TimelineRow({ item, onNavigate }: { item: TimelineItem; onNavigate: (path: string) => void }) {
  const { tx, t, language } = useI18n();
  const icon = {
    alert: <AlertTriangle className={cn("h-3.5 w-3.5", item.level === "critical" ? "text-destructive" : "text-warning")} />,
    resolved: <CheckCircle2 className="h-3.5 w-3.5 text-success" />,
    fix: <Hammer className="h-3.5 w-3.5 text-primary" />,
    maintenance: <Wrench className="h-3.5 w-3.5 text-muted-foreground" />,
    change: <History className="h-3.5 w-3.5 text-muted-foreground" />,
    launch: <Rocket className="h-3.5 w-3.5 text-primary" />,
  }[item.kind];
  const verb = { alert: tx("告警", "Alert"), resolved: tx("恢复", "Cleared"), fix: tx("处置", "Fix"), maintenance: tx("维护", "Maintenance"), change: tx("变更", "Change"), launch: t("blueprints.storyVerb") }[item.kind];
  const title = language === "en-US" && item.titleEn ? item.titleEn : item.title;
  // A launch opens its run (with the delivery sheet) in the task center.
  const target = item.kind === "launch" ? `/tasks?task=${encodeURIComponent(item.id || "")}` : `/alerts?event=${encodeURIComponent(item.id || "")}`;
  const link = item.id && item.kind !== "change" && item.kind !== "maintenance";
  const body = (
    <>
      <span className="absolute -left-[27px] top-2.5 grid h-5 w-5 place-items-center rounded-full border bg-background">{icon}</span>
      <span className="min-w-0 flex-1">
        <span className="block truncate text-sm"><span className="mr-1.5 text-xs text-muted-foreground">{verb}</span>{title}</span>
        {item.detail && <span className="block truncate text-xs text-muted-foreground">{item.kind === "maintenance" ? tx("到 {at}", "until {at}", { at: formatTimestamp(item.detail) }) : item.detail}</span>}
      </span>
      <span className="shrink-0 text-xs text-muted-foreground num">{formatTimestamp(item.at)}</span>
      {link && <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />}
    </>
  );
  return (
    <li className="relative">
      {link ? <PlainButton type="button" className="flex w-full items-start gap-3 rounded-md px-2 py-2 text-left hover:bg-muted/40" onClick={() => onNavigate(target)}>{body}</PlainButton>
        : <div className="flex items-start gap-3 px-2 py-2">{body}</div>}
    </li>
  );
}

const impactIcon = { site: Globe, probe: Radar, cluster: Boxes, app: Package, container: Container } as const;

type LiveState = "loading" | "done" | "error";
type Live = { sites: ImpactItem[]; containers: ImpactItem[]; siteState: LiveState; containerState: LiveState; siteError?: string; containerError?: string };

/** useLiveImpact reads what the panel does not keep, straight from the host:
 * its websites (nginx) and running containers. Each part fills in when it
 * answers, so a slow host never holds the rest of the view back. */
function useLiveImpact(hostId: string, enabled: boolean, round: number) {
  const { t } = useI18n();
  const [live, setLive] = useState<Live>({ sites: [], containers: [], siteState: "loading", containerState: "loading" });
  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();
    setLive({ sites: [], containers: [], siteState: "loading", containerState: "loading" });
    const update = (change: Partial<Live>) => { if (!controller.signal.aborted) setLive((current) => ({ ...current, ...change })); };
    v8Api.runHostOperation(hostId, "website", { area: "website", action: "list" } as V8HostOperationRequest, { signal: controller.signal })
      .then((response) => {
        const output = String((response.result as Record<string, unknown> | undefined)?.output ?? "");
        const managed = parseWebsiteList(output).sites.map((site): ImpactItem => ({ kind: "site", name: site.domain, detail: site.proxy ? `→ ${site.proxy}` : site.root, state: site.enabled ? "active" : "stopped", link: "/websites" }));
        const known = new Set(managed.map((site) => site.name));
        const existing = parseExistingSites(output).filter((site) => site.names.length && !known.has(site.names[0])).map((site): ImpactItem => ({ kind: "site", name: site.names[0], detail: site.proxy ? `→ ${site.proxy}` : site.root || site.listen.join(" "), state: "active", link: "/websites" }));
        update({ sites: [...managed, ...existing], siteState: "done" });
      })
      .catch((error) => update({ siteState: "error", siteError: errorMessage(error, t) }));
    v8Api.getDockerSnapshot(hostId, { signal: controller.signal })
      .then((snapshot) => update({ containers: (snapshot.containers || []).map((container): ImpactItem => ({ kind: "container", name: container.name, detail: [container.image, container.ports].filter(Boolean).join(" · "), state: /^up/i.test(container.status) ? "running" : "stopped", link: "/docker" })), containerState: "done" }))
      .catch((error) => update({ containerState: "error", containerError: errorMessage(error, t) }));
    return () => controller.abort();
  }, [hostId, enabled, round]); // eslint-disable-line react-hooks/exhaustive-deps
  return live;
}

/** HostImpact: what stops working if this host goes down. The compact form
 * (on an alert) shows only what the panel already knows; the full one also
 * reads the host's websites and containers. */
export function HostImpact({ hostId, onNavigate, compact }: { hostId: string; onNavigate: (path: string) => void; compact?: boolean }) {
  const { tx, t } = useI18n();
  const [round, setRound] = useState(0);
  const result = useV8Query<{ items?: ImpactItem[] }>((signal) => v8Api.call("GET", `/api/v8/alert-center/hosts/${encodeURIComponent(hostId)}/impact`, undefined, { signal }), [hostId, round], { passSignal: true, staleWhileRevalidate: true, dedupKey: `host-impact-${hostId}-${round}` });
  const live = useLiveImpact(hostId, !compact, round);
  const items = useMemo(() => {
    const known = result.data?.items || [];
    if (compact) return known;
    const names = new Set(known.map((item) => `${item.kind}:${item.name}`));
    return [...known, ...[...live.sites, ...live.containers].filter((item) => !names.has(`${item.kind}:${item.name}`))];
  }, [result.data, live, compact]);
  const title = { site: tx("网站", "Sites"), probe: tx("拨测", "Probes"), cluster: tx("K8s 集群", "Clusters"), app: tx("应用", "Apps"), container: tx("容器", "Containers") };
  if (compact) {
    if (result.loading && !result.data) return <div className="flex items-center gap-2 py-1 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("正在盘点受影响的服务…", "Finding what is affected…")}</div>;
    if (!items.length) return null;
    const groups = (Object.keys(title) as ImpactItem["kind"][]).map((kind) => ({ kind, rows: items.filter((item) => item.kind === kind) })).filter((group) => group.rows.length);
    return (
      <p className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
        <ServerCog className="h-3.5 w-3.5" />{tx("可能受影响：", "May be affected:")}
        {groups.map((group) => <span key={group.kind} className="rounded-full bg-muted px-2 py-0.5">{title[group.kind]} {group.rows.slice(0, 3).map((row) => row.name).join(listSep())}{group.rows.length > 3 ? tx(" 等 {n} 个", " and {n} more", { n: group.rows.length - 3 }) : ""}</span>)}
      </p>
    );
  }
  // Sites and containers keep a section while they are being read.
  const kinds = (Object.keys(title) as ImpactItem["kind"][]).filter((kind) => items.some((item) => item.kind === kind) || (kind === "site" && live.siteState === "loading") || (kind === "container" && live.containerState === "loading"));
  const reading = live.siteState === "loading" || live.containerState === "loading" || (result.loading && !result.data);
  const failures = [live.siteState === "error" ? tx("网站：{e}", "Sites: {e}", { e: live.siteError || "" }) : "", live.containerState === "error" ? tx("容器：{e}", "Containers: {e}", { e: live.containerError || "" }) : ""].filter(Boolean);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{tx("这台主机出问题时，下面这些会一起受影响。", "If this host has a problem, these go down with it.")}</p>
        {reading ? <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground"><Loader2 className="h-3.5 w-3.5 animate-spin" />{tx("正在读取主机上的网站和容器…", "Reading the host's sites and containers…")}</span>
          : <Button size="sm" variant="ghost" className="h-7 text-xs" onClick={() => setRound((value) => value + 1)}><RefreshCw className="h-3.5 w-3.5" />{tx("重新盘点", "Check again")}</Button>}
      </div>
      {result.error && <p role="alert" className="text-sm text-destructive">{errorMessage(result.error, t)}</p>}
      {!reading && !items.length ? (
        <p className="py-8 text-center text-sm text-muted-foreground">{tx("没有发现依赖这台主机的网站、集群、应用或容器。", "Nothing found that depends on this host: no site, cluster, app or container.")}</p>
      ) : (
        <div className="grid gap-3 md:grid-cols-2">
          {kinds.map((kind) => {
            const Icon = impactIcon[kind];
            const rows = items.filter((item) => item.kind === kind);
            const loading = (kind === "site" && live.siteState === "loading") || (kind === "container" && live.containerState === "loading");
            return (
              <section key={kind} className="rounded-xl border">
                <p className="flex items-center gap-1.5 border-b px-3 py-2 text-sm font-medium"><Icon className="h-4 w-4 text-primary" />{title[kind]}<span className="num text-xs text-muted-foreground">{rows.length || ""}</span>{loading && <Loader2 className="ml-auto h-3.5 w-3.5 animate-spin text-muted-foreground" />}</p>
                <ul className="divide-y">
                  {rows.slice(0, 20).map((row, index) => (
                    <li key={`${row.name}-${index}`}>
                      <PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-muted/40" onClick={() => row.link && onNavigate(row.link)}>
                        <span className={cn("h-2 w-2 shrink-0 rounded-full", stateDot(row.state))} aria-hidden />
                        <span className="min-w-0 flex-1"><span className="block truncate text-sm">{row.name}</span>{row.detail && <span className="block truncate text-xs text-muted-foreground">{row.detail}</span>}</span>
                        {row.availability ? <span className="num shrink-0 text-xs text-muted-foreground">{row.availability.toFixed(2)}%</span> : null}
                      </PlainButton>
                    </li>
                  ))}
                  {rows.length > 20 && <li className="px-3 py-1.5 text-xs text-muted-foreground">{tx("另外 {n} 项", "{n} more", { n: rows.length - 20 })}</li>}
                  {!rows.length && loading && Array.from({ length: 2 }, (_, index) => <li key={index} className="px-3 py-2"><div className="h-3.5 w-2/3 animate-pulse rounded bg-muted" /></li>)}
                </ul>
              </section>
            );
          })}
        </div>
      )}
      {failures.length > 0 && <p className="text-xs text-muted-foreground">{tx("有些没能读到：", "Some could not be read: ")}{failures.join("; ")}</p>}
    </div>
  );
}

function stateDot(state?: string) {
  switch ((state || "").toLowerCase()) {
    case "up": case "active": case "running": case "connected": case "healthy": case "ok": case "online": case "installed": case "deployed": case "ready":
      return "bg-success";
    case "down": case "failed": case "error": case "stopped": case "offline": case "unreachable":
      return "bg-destructive";
    case "slow": case "issuing": case "degraded": case "deploying": case "pending":
      return "bg-warning";
    default:
      return "bg-muted-foreground/40";
  }
}
