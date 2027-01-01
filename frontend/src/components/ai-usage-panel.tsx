import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { ErrorNotice } from "@/components/error-notice";
import { useEffect, useMemo, useState } from "react";
import { BarChart3, Loader2, RefreshCw, Save, ThumbsDown, ThumbsUp, Trophy } from "lucide-react";
import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/i18n";
import "@/i18n/pages/ai-usage-months";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { seriesColor } from "@/lib/chart-colors";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import "@/i18n/pages/ai-usage-panel";

type UsageDay = { day: string; requests: number; tokens: number; failures: number; estimated: number };
export type UsageModel = { providerId: string; providerName?: string; model: string; requests: number; tokens: number; failures: number; monthTokens: number; monthCost?: number; days: number[] };
export type ModelPrice = { providerId: string; model: string; input: number; output: number; cacheRead?: number; cacheWrite?: number };
export type UsageMonth = { month: string; tokens: number; requests: number; failures: number; cost: number; unpriced: number };
export type Usage = { months?: UsageMonth[]; budget: { monthlyTokens: number; warnPercent: number; currency?: string; prices?: ModelPrice[] }; monthCost?: number; currency?: string; unpricedModels?: number; monthTokens: number; monthCachedTokens?: number; requests: number; failures: number; days: UsageDay[]; models: UsageModel[] };

// One colour per model, in ranking order; the rest share the last one.
const palette = ["hsl(var(--primary))", ...Array.from({ length: 7 }, (_, index) => seriesColor(index + 1)), "hsl(var(--muted-foreground))"];

export function formatTokens(value: number) {
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`;
  if (value >= 1000) return `${(value / 1000).toFixed(1)}K`;
  return String(value);
}

/** An estimated amount in the configured currency (CNY when none is set). */
export function formatCost(value: number, currency = "CNY") {
  const symbol = currency === "CNY" ? "¥" : currency === "USD" ? "$" : `${currency} `;
  return `${symbol}${value < 1 ? value.toFixed(4) : value.toFixed(2)}`;
}

function colorOf(index: number) {
  return palette[Math.min(index, palette.length - 1)];
}

/** Models ranked by tokens over the period, the heaviest first. */
function ranked(usage: Usage | undefined) {
  return [...(usage?.models || [])].sort((left, right) => right.tokens - left.tokens);
}

function useUsage() {
  return useV8Query("ai-usage", () => v8Api.call<{ usage: Usage }>("GET", "/api/v8/ai/usage?days=30"), [], { retry: 0, cacheTtlMs: 60_000 });
}

/** A model's figures, shown under its row once it is tapped or clicked. */
function ModelDetail({ item, color, total, tx, currency }: { item: UsageModel; color: string; total: number; currency?: string; tx: (zh: string, en: string, values?: Record<string, string | number>) => string }) {
  const share = total > 0 ? Math.round((item.tokens / total) * 100) : 0;
  return (
    <span className="mt-1 block rounded-lg border border-border/80 bg-muted/30 p-2.5 text-micro text-foreground">
      <span className="flex items-center gap-1.5 font-medium"><span className="h-2 w-2 rounded-full" style={{ background: color }} />{item.model || "—"}</span>
      <span className="mt-1 block break-all text-muted-foreground">{item.providerId}</span>
      <span className="mt-1.5 grid grid-cols-2 gap-x-2 gap-y-0.5 tabular-nums">
        <span className="text-muted-foreground">{tx("近 30 天", "30 days")}</span><span>{formatTokens(item.tokens)} tokens</span>
        <span className="text-muted-foreground">{tx("本月", "This month")}</span><span>{formatTokens(item.monthTokens)}</span>
        {item.monthCost !== undefined && <><span className="text-muted-foreground">{tx("本月费用", "Cost this month")}</span><span>{formatCost(item.monthCost, currency)}</span></>}
        <span className="text-muted-foreground">{tx("请求", "Requests")}</span><span>{item.requests}</span>
        <span className="text-muted-foreground">{tx("失败", "Failed")}</span><span>{item.failures}</span>
        <span className="text-muted-foreground">{tx("占比", "Share")}</span><span>{share}%</span>
      </span>
    </span>
  );
}

/** Daily tokens stacked by model; hovering a day lists its models. */
function StackedDays({ usage, models, height, tx, inline }: { usage: Usage; models: UsageModel[]; height: number; inline?: boolean; tx: (zh: string, en: string, values?: Record<string, string | number>) => string }) {
  const [hover, setHover] = useState<number | null>(null);
  const peak = Math.max(1, ...usage.days.map((day) => day.tokens));
  return (
    <div className="relative" onMouseLeave={() => !inline && setHover(null)}>
      <div className="flex items-end gap-[2px]" style={{ height }}>
        {usage.days.map((day, index) => (
          <div key={day.day} className={cn("flex h-full flex-1 flex-col-reverse rounded-t-sm", hover === index && "bg-muted/60")} onPointerEnter={(event) => event.pointerType !== "touch" && setHover(index)} onClick={() => setHover((current) => (current === index && inline ? null : index))}>
            {models.map((model, rank) => {
              const value = model.days?.[index] || 0;
              return value > 0 ? <div key={model.providerId + model.model} style={{ height: `${(value / peak) * 100}%`, background: colorOf(rank) }} className="w-full first:rounded-b-none last:rounded-t-sm" /> : null;
            })}
            {day.tokens === 0 && <div className="h-px w-full bg-border" />}
          </div>
        ))}
      </div>
      {hover !== null && usage.days[hover] && (
        <div className={cn("text-micro text-foreground", inline ? "mt-2 rounded-lg border border-border/80 bg-muted/30 p-2" : "pointer-events-none absolute bottom-full z-30 mb-1 w-52 max-w-full rounded-lg border border-border/80 bg-card p-2 shadow-elev3", !inline && (hover > usage.days.length / 2 ? "right-0" : "left-0"))}>
          <p className="font-medium">{usage.days[hover].day}</p>
          <p className="text-muted-foreground">{formatTokens(usage.days[hover].tokens)} tokens · {usage.days[hover].requests} {tx("次请求", "requests")}</p>
          {models.filter((model) => (model.days?.[hover] || 0) > 0).map((model) => (
            <p key={model.providerId + model.model} className="mt-0.5 flex items-center gap-1.5 tabular-nums">
              <span className="h-2 w-2 shrink-0 rounded-full" style={{ background: colorOf(models.indexOf(model)) }} />
              <span className="min-w-0 flex-1 truncate">{model.model}</span>
              <span>{formatTokens(model.days[hover])}</span>
            </p>
          ))}
        </div>
      )}
    </div>
  );
}

function Ranking({ models, total, tx, compact, currency, onPick }: { models: UsageModel[]; total: number; currency?: string; tx: (zh: string, en: string, values?: Record<string, string | number>) => string; compact?: boolean; onPick?: () => void }) {
  const top = models[0]?.tokens || 1;
  const [open, setOpen] = useState<string | null>(null);
  if (!models.length) return <p className="text-micro text-muted-foreground">{tx("还没有用量", "No usage yet")}</p>;
  return (
    <ol className="space-y-1">
      {models.map((item, index) => (
        <li key={item.providerId + item.model} className="text-micro">
        <PlainButton type="button" className="relative flex w-full items-center gap-1.5 rounded text-left hover:bg-muted/40" style={{ minHeight: 0 }} aria-expanded={open === item.providerId + item.model} onClick={() => (onPick ? onPick() : setOpen((current) => (current === item.providerId + item.model ? null : item.providerId + item.model)))}>
          <span className={cn("grid h-4 w-4 shrink-0 place-items-center rounded text-micro font-semibold tabular-nums", index === 0 ? "bg-warning/20 text-warning" : "bg-muted text-muted-foreground")}>{index + 1}</span>
          <span className="h-2 w-2 shrink-0 cursor-default rounded-full" style={{ background: colorOf(index) }} />
          <span className="min-w-0 flex-1">
            <span className="block truncate" title={item.providerName || item.providerId}>{item.model || "—"}{models.some((other) => other !== item && other.model === item.model) && <span className="ml-1 text-muted-foreground">· {item.providerName || item.providerId.slice(0, 8)}</span>}</span>
            {!compact && <span className="mt-0.5 block h-1 overflow-hidden rounded-full bg-muted"><span className="block h-full rounded-full" style={{ width: `${(item.tokens / top) * 100}%`, background: colorOf(index) }} /></span>}
          </span>
          <span className="shrink-0 tabular-nums text-muted-foreground">{formatTokens(item.tokens)}</span>
        </PlainButton>
        {open === item.providerId + item.model && <ModelDetail item={item} color={colorOf(index)} total={total} tx={tx} currency={currency} />}
        </li>
      ))}
    </ol>
  );
}

/** The small usage panel under "Model settings" in the assistant sidebar. */
export function AIUsageSidebar({ refreshKey, compact }: { refreshKey?: number; compact?: boolean }) {
  const { t, tx } = useI18n();
  const usage = useUsage();
  const [open, setOpen] = useState(false);
  const data = usage.data?.usage;
  useEffect(() => {
    if (refreshKey) usage.reload();
    // Reload after each answer only.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [refreshKey]);
  const models = useMemo(() => ranked(data), [data]);
  const total = models.reduce((sum, item) => sum + item.tokens, 0);
  const limit = data?.budget.monthlyTokens || 0;
  const percent = data && limit > 0 ? Math.min(100, (data.monthTokens / limit) * 100) : 0;
  return (
    <div className="rounded-lg border border-border/60 bg-background/60 px-2.5 py-2">
      <PlainButton type="button" onClick={() => setOpen(true)} className="flex w-full items-center gap-1.5 text-left text-xs font-medium text-foreground/80 hover:text-foreground" title={t("aiUsagePanel.usageDetailsAndBudget")}>
        <BarChart3 className="h-3.5 w-3.5 text-primary" />
        <span className="flex-1">{t("aiUsagePanel.usage")}</span>
        {data && <span className="tabular-nums text-micro text-muted-foreground">{t("aiUsagePanel.thisMonth", { n: formatTokens(data.monthTokens) })}</span>}
      </PlainButton>
      {!data ? (
        <p className="mt-1.5 flex items-center gap-1 text-micro text-muted-foreground">{usage.loading ? <Loader2 className="h-3 w-3 animate-spin" /> : null}{usage.loading ? t("aiUsagePanel.loading") : t("aiUsagePanel.usageUnavailable")}</p>
      ) : (
        <div className="mt-1.5 space-y-2">
          {limit > 0 && (
            <div title={t("aiUsagePanel.ofThisMonth", { used: formatTokens(data.monthTokens), limit: formatTokens(limit) })}>
              <div className="h-1.5 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent >= 100 ? "bg-destructive" : percent >= (data.budget.warnPercent || 80) ? "bg-warning" : "bg-primary")} style={{ width: `${percent}%` }} /></div>
              <p className="mt-0.5 text-micro tabular-nums text-muted-foreground">{t("aiUsagePanel.ofBudget", { p: percent.toFixed(0) })}</p>
            </div>
          )}
          {!compact && <StackedDays usage={data} models={models} height={36} tx={tx} />}
          {!compact && <div className="flex items-center gap-1 text-micro text-muted-foreground"><Trophy className="h-3 w-3" />{t("aiUsagePanel.modelsByTokens30")}</div>}
          {!compact && <Ranking models={models.slice(0, 5)} total={total} tx={tx} currency={data.currency} compact onPick={() => setOpen(true)} />}
          {!compact && models.length > 5 && <PlainButton type="button" className="text-micro text-primary hover:underline" onClick={() => setOpen(true)}>{t("aiUsagePanel.allModels", { n: models.length })}</PlainButton>}
        </div>
      )}
      <AIUsageDialog open={open} onOpenChange={setOpen} />
    </div>
  );
}

/** Full usage view: budget, daily tokens by model, and the model ranking. */
export function AIUsageDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const usage = useUsage();
  const [budget, setBudget] = useState("");
  const data = usage.data?.usage;
  useEffect(() => {
    if (data) setBudget(data.budget.monthlyTokens ? String(data.budget.monthlyTokens) : "");
  }, [data]);
  useEffect(() => {
    if (open) usage.reload();
    // Fresh figures each time the dialog opens.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const models = useMemo(() => ranked(data), [data]);
  const total = models.reduce((sum, item) => sum + item.tokens, 0);
  async function saveBudget() {
    try {
      await v8Api.call("PUT", "/api/v8/ai/budget", { monthlyTokens: Number(budget || 0), warnPercent: data?.budget.warnPercent || 80 });
      usage.reload();
      toast(t("aiUsagePanel.budgetSaved"));
    } catch (error) {
      toast(t("aiUsagePanel.saveFailed"), errorMessage(error, t));
    }
  }
  const limit = data?.budget.monthlyTokens || 0;
  const percent = data && limit > 0 ? Math.min(100, (data.monthTokens / limit) * 100) : 0;
  const warn = limit > 0 && percent >= (data?.budget.warnPercent || 80);
  const estimated = (data?.days || []).reduce((sum, day) => sum + day.estimated, 0);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-w-3xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><BarChart3 className="h-4 w-4 text-primary" />{t("aiUsagePanel.usageAndBudget")}</DialogTitle>
          <DialogDescription>{t("aiUsagePanel.tokensPerModelOver")}</DialogDescription>
        </DialogHeader>
        {!data ? (
          usage.error ? <ErrorNotice error={usage.error} onRetry={usage.reload} compact /> : <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />
        ) : (
          <div className="space-y-4">
            <section className="grid grid-cols-2 gap-2 sm:grid-cols-4 sm:gap-3">
              <div className="rounded-xl border p-3"><p className="text-xs text-muted-foreground">{t("aiUsagePanel.tokensThisMonth")}</p><p className="mt-1 text-xl font-semibold tabular-nums">{formatTokens(data.monthTokens)}</p>{data.monthCachedTokens ? <p className="text-micro text-muted-foreground">{t("aiUsagePanel.fromCache", { n: formatTokens(data.monthCachedTokens) })}</p> : null}</div>
              <div className="rounded-xl border p-3"><p className="text-xs text-muted-foreground">{t("aiUsagePanel.tokens30Days")}</p><p className="mt-1 text-xl font-semibold tabular-nums">{formatTokens(total)}</p></div>
              <div className="rounded-xl border p-3"><p className="text-xs text-muted-foreground">{t("aiUsagePanel.requests30Days")}</p><p className="mt-1 text-xl font-semibold tabular-nums">{data.requests}</p>{data.failures ? <p className="text-micro text-destructive">{t("aiUsagePanel.failed", { n: data.failures })}</p> : null}</div>
              <div className="rounded-xl border p-3" title={t("aiUsagePanel.estimatedFromThePrices")}><p className="text-xs text-muted-foreground">{t("aiUsagePanel.costThisMonthEst")}</p><p className="mt-1 text-xl font-semibold tabular-nums">{formatCost(data.monthCost || 0, data.currency)}</p>{data.unpricedModels ? <p className="text-micro text-warning">{t("aiUsagePanel.modelsWithoutAPrice", { n: data.unpricedModels })}</p> : null}</div>
            </section>
            <section className="space-y-2 rounded-xl border p-3">
              <div className="flex flex-wrap items-center gap-2">
                <p className="w-full text-sm font-medium sm:mr-auto sm:w-auto">{t("aiUsagePanel.monthlyBudget")}</p>
                <Input type="number" inputMode="numeric" min={0} step={100000} className="h-9 min-w-0 flex-1 rounded-lg border bg-background px-2.5 text-sm sm:h-8 sm:w-40 sm:flex-none" placeholder={t("aiUsagePanel.n0Unlimited")} value={budget} onChange={(event) => setBudget(event.target.value)} />
                <span className="text-xs text-muted-foreground">tokens</span>
                <Button size="sm" onClick={() => void saveBudget()}><Save className="h-3.5 w-3.5" />{t("aiUsagePanel.save")}</Button>
              </div>
              {limit > 0 ? (
                <>
                  <div className="h-2 overflow-hidden rounded-full bg-muted"><div className={cn("h-full rounded-full", percent >= 100 ? "bg-destructive" : warn ? "bg-warning" : "bg-primary")} style={{ width: `${percent}%` }} /></div>
                  <p className="text-xs text-muted-foreground">{t("aiUsagePanel.ofUsedWhenIt", { used: formatTokens(data.monthTokens), limit: formatTokens(limit), percent: percent.toFixed(0) })}</p>
                </>
              ) : <p className="text-xs text-muted-foreground">{t("aiUsagePanel.noBudgetSetUsage")}</p>}
            </section>
            <section className="rounded-xl border p-3">
              <div className="mb-2 flex items-center gap-2">
                <p className="mr-auto text-sm font-medium">{t("aiUsagePanel.dailyTokensByModel")}</p>
                <Button size="icon" variant="ghost" className="h-7 w-7" onClick={() => usage.reload()} aria-label={t("aiUsagePanel.refresh")}><RefreshCw className="h-3.5 w-3.5" /></Button>
              </div>
              <StackedDays usage={data} models={models} height={120} tx={tx} inline />
              <div className="mt-1 flex justify-between text-micro text-muted-foreground"><span>{data.days[0]?.day}</span><span>{data.days[data.days.length - 1]?.day}</span></div>
              {estimated > 0 && <p className="mt-2 text-xs text-muted-foreground">{t("aiUsagePanel.requestsCameFromA", { n: estimated })}</p>}
            </section>
            {data.months?.length ? <MonthTable months={data.months} currency={data.currency} /> : null}
            <section className="rounded-xl border p-3">
              <p className="mb-2 flex items-center gap-1.5 text-sm font-medium"><Trophy className="h-4 w-4 text-warning" />{t("aiUsagePanel.modelsByTokens")}</p>
              <Ranking models={models} total={total} tx={tx} currency={data.currency} />
            </section>
            <AnswerRatings open={open} />
            <PriceTable usage={data} models={models} onSaved={() => usage.reload()} />
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** Tokens and estimated cost for each of the last months, the current one last. */
function MonthTable({ months, currency }: { months: UsageMonth[]; currency?: string }) {
  const { t } = useI18n();
  const peak = Math.max(1, ...months.map((item) => item.tokens));
  return (
    <section className="rounded-xl border p-3" data-testid="ai-usage-months">
      <p className="mb-2 text-sm font-medium">{t("aiUsageMonths.title")}</p>
      <div className="overflow-x-auto">
        <Table dense className="min-w-full">
          <TableHeader>
            <TableRow>
              <TableHead>{t("aiUsageMonths.month")}</TableHead>
              <TableHead>{t("aiUsageMonths.tokens")}</TableHead>
              <TableHead className="text-right">{t("aiUsageMonths.requests")}</TableHead>
              <TableHead className="text-right">{t("aiUsageMonths.cost")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {[...months].reverse().map((item) => (
              <TableRow key={item.month}>
                <TableCell className="tabular-nums">{item.month}</TableCell>
                <TableCell>
                  <div className="flex items-center gap-2">
                    <div className="h-1.5 w-24 overflow-hidden rounded-full bg-muted"><div className="h-full rounded-full bg-primary" style={{ width: `${(item.tokens / peak) * 100}%` }} /></div>
                    <span className="tabular-nums">{formatTokens(item.tokens)}</span>
                  </div>
                </TableCell>
                <TableCell className="text-right tabular-nums">{item.requests}</TableCell>
                <TableCell className="text-right tabular-nums" title={item.unpriced ? t("aiUsageMonths.unpriced", { n: item.unpriced }) : undefined}>{formatCost(item.cost, currency)}{item.unpriced ? " *" : ""}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
      <p className="mt-2 text-micro text-muted-foreground">{t("aiUsageMonths.note")}</p>
    </section>
  );
}

export type RatingStats = { up: number; down: number; models: Array<{ model: string; up: number; down: number }>; recent: Array<{ messageId: string; conversationId: string; note?: string; model?: string; createdAt: string; title?: string }> };

/** Share of rated answers marked helpful, as a whole percentage; null with none rated. */
export function helpfulShare(up: number, down: number): number | null {
  return up + down > 0 ? Math.round((up / (up + down)) * 100) : null;
}

/** How the answers were rated over 30 days: overall, by model, and the latest unhelpful ones with what was wrong. */
function AnswerRatings({ open }: { open: boolean }) {
  const { t } = useI18n();
  const query = useV8Query("ai-rating-stats", () => v8Api.call<{ stats: RatingStats }>("GET", "/api/v8/ai/ratings", undefined, { query: { days: 30 } }), [], { retry: 0, cacheTtlMs: 60_000 });
  useEffect(() => {
    if (open) query.reload();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const stats = query.data?.stats;
  const share = stats ? helpfulShare(stats.up, stats.down) : null;
  return (
    <section className="space-y-2 rounded-xl border p-3">
      <p className="flex items-center gap-1.5 text-sm font-medium"><ThumbsUp className="h-4 w-4 text-primary" />{t("aiUsagePanel.answerRatings30Days")}</p>
      {query.error ? <ErrorNotice error={query.error} onRetry={query.reload} /> : !stats ? <Loader2 className="h-4 w-4 animate-spin text-muted-foreground" /> : share === null ? (
        <p className="text-xs text-muted-foreground">{t("aiUsagePanel.noRatingsYetUse")}</p>
      ) : (
        <>
          <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-muted-foreground">
            <span><span className="text-xl font-semibold tabular-nums text-foreground">{share}%</span> {t("aiUsagePanel.helpful")}</span>
            <span className="inline-flex items-center gap-1"><ThumbsUp className="h-3 w-3" />{stats.up}</span>
            <span className="inline-flex items-center gap-1"><ThumbsDown className="h-3 w-3" />{stats.down}</span>
          </div>
          <div className="space-y-1.5">
            {stats.models.map((model) => {
              const rated = model.up + model.down;
              return (
                <div key={model.model || "-"} className="text-xs">
                  <div className="flex justify-between gap-2"><span className="truncate">{model.model || t("aiUsagePanel.unknownModel")}</span><span className="shrink-0 tabular-nums text-muted-foreground">{helpfulShare(model.up, model.down)}% · {t("aiUsagePanel.rated", { n: rated })}</span></div>
                  <div className="mt-1 flex h-1.5 overflow-hidden rounded-full bg-muted" aria-hidden><span className="bg-primary" style={{ width: `${(model.up / rated) * 100}%` }} /><span className="bg-destructive/70" style={{ width: `${(model.down / rated) * 100}%` }} /></div>
                </div>
              );
            })}
          </div>
          {stats.recent.length > 0 && (
            <div className="space-y-1 border-t pt-2">
              <p className="text-xs text-muted-foreground">{t("aiUsagePanel.latestUnhelpfulAnswers")}</p>
              {stats.recent.slice(0, 8).map((item) => (
                <div key={item.messageId} className="rounded-lg bg-muted/40 px-2.5 py-1.5 text-xs">
                  <div className="flex justify-between gap-2">{item.title ? <a className="truncate font-medium hover:text-primary hover:underline" href={`/app/ai?conversation=${encodeURIComponent(item.conversationId)}`} title={t("aiUsagePanel.openConversation")}>{item.title}</a> : <span className="truncate font-medium">{t("aiUsagePanel.conversationDeleted")}</span>}<span className="shrink-0 text-muted-foreground">{item.model}</span></div>
                  {item.note && <p className="mt-0.5 text-muted-foreground">{item.note}</p>}
                </div>
              ))}
            </div>
          )}
        </>
      )}
    </section>
  );
}

/** Per-model prices (per million tokens) that turn tokens into an estimated cost. */
function PriceTable({ usage, models, onSaved }: { usage: Usage; models: UsageModel[]; onSaved: () => void }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const key = (providerId: string, model: string) => `${providerId}\u0000${model}`;
  const [currency, setCurrency] = useState("CNY");
  const [prices, setPrices] = useState<Record<string, { input: string; output: string; cacheRead?: string; cacheWrite?: string }>>({});
  const [saving, setSaving] = useState(false);
  useEffect(() => {
    setCurrency(usage.budget.currency || "CNY");
    const next: Record<string, { input: string; output: string; cacheRead?: string; cacheWrite?: string }> = {};
    for (const price of usage.budget.prices || []) next[key(price.providerId, price.model)] = { input: String(price.input || ""), output: String(price.output || ""), cacheRead: String(price.cacheRead ?? ""), cacheWrite: String(price.cacheWrite ?? "") };
    setPrices(next);
  }, [usage]);
  // Models used in the period plus any priced model no longer in use.
  const rows = [...models.map((item) => ({ providerId: item.providerId, model: item.model })), ...(usage.budget.prices || []).filter((price) => !models.some((item) => item.providerId === price.providerId && item.model === price.model))];
  const edit = (id: string, field: "input" | "output" | "cacheRead" | "cacheWrite", value: string) => setPrices((current) => ({ ...current, [id]: { ...(current[id] ?? { input: "", output: "" }), [field]: value } }));
  async function save() {
    setSaving(true);
    try {
      const list = rows.map((row) => {
        const price = prices[key(row.providerId, row.model)];
        return { providerId: row.providerId, model: row.model, input: Number(price?.input || 0), output: Number(price?.output || 0),
          cacheRead: price?.cacheRead ? Number(price.cacheRead) : undefined,
          cacheWrite: price?.cacheWrite ? Number(price.cacheWrite) : undefined };
      }).filter((row) => row.input > 0 || row.output > 0);
      await v8Api.call("PUT", "/api/v8/ai/budget", { monthlyTokens: usage.budget.monthlyTokens || 0, warnPercent: usage.budget.warnPercent || 80, currency, prices: list });
      onSaved();
      toast(t("aiUsagePanel.pricesSaved"));
    } catch (error) {
      toast(t("aiUsagePanel.saveFailed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }
  return (
    <section className="space-y-2 rounded-xl border p-3">
      <div className="flex flex-wrap items-center gap-2">
        <p className="mr-auto text-sm font-medium">{t("aiUsagePanel.modelPrices")}</p>
        <Select className="w-auto h-8 rounded-lg border bg-background px-2 text-sm" value={currency} onChange={(event) => setCurrency(event.target.value)} aria-label={t("aiUsagePanel.currency")}>
          <option value="CNY">CNY ¥</option>
          <option value="USD">USD $</option>
        </Select>
        <Button size="sm" disabled={saving} onClick={() => void save()}>{saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}{t("aiUsagePanel.save")}</Button>
      </div>
      <p className="text-xs text-muted-foreground">{t("aiUsagePanel.enterEachModelS")}</p>
      {rows.length ? (
        <>
        <div className="space-y-2 sm:hidden">
          {rows.map((row) => {
            const id = key(row.providerId, row.model);
            const used = models.find((item) => item.providerId === row.providerId && item.model === row.model);
            return (
              <div key={id} className="rounded-lg border p-2.5 text-xs">
                <div className="flex items-start gap-2">
                  <span className="min-w-0 flex-1"><span className="block truncate font-medium">{row.model}</span><span className="block truncate text-micro text-muted-foreground">{row.providerId}</span></span>
                  <span className="shrink-0 tabular-nums text-muted-foreground">{used?.monthCost !== undefined ? formatCost(used.monthCost, usage.currency) : "—"}</span>
                </div>
                <div className="mt-2 grid grid-cols-2 gap-2">
                  <label className="space-y-1"><span className="text-micro text-muted-foreground">{t("aiUsagePanel.input1m")}</span><Input type="number" inputMode="decimal" min={0} step="0.01" className="h-9 w-full rounded-md border bg-background px-2" value={prices[id]?.input || ""} onChange={(event) => edit(id, "input", event.target.value)} /></label>
                  <label className="space-y-1"><span className="text-micro text-muted-foreground">{t("aiUsagePanel.output1m")}</span><Input type="number" inputMode="decimal" min={0} step="0.01" className="h-9 w-full rounded-md border bg-background px-2" value={prices[id]?.output || ""} onChange={(event) => edit(id, "output", event.target.value)} /></label>
                  <label className="space-y-1"><span className="text-micro text-muted-foreground">{t("aiUsagePanel.cacheRead")}</span><Input type="number" inputMode="decimal" min={0} step="any" className="h-9 w-full rounded-md border bg-background px-2" value={prices[id]?.cacheRead || ""} onChange={(event) => edit(id, "cacheRead", event.target.value)} /></label>
                  <label className="space-y-1"><span className="text-micro text-muted-foreground">{t("aiUsagePanel.cacheWrite")}</span><Input type="number" inputMode="decimal" min={0} step="any" className="h-9 w-full rounded-md border bg-background px-2" value={prices[id]?.cacheWrite || ""} onChange={(event) => edit(id, "cacheWrite", event.target.value)} /></label>
                </div>
              </div>
            );
          })}
        </div>
        <div className="hidden overflow-x-auto sm:block">
          <Table dense>
            <TableHeader><TableRow><TableHead>{t("aiUsagePanel.model")}</TableHead><TableHead>{t("aiUsagePanel.input1m")}</TableHead><TableHead>{t("aiUsagePanel.output1m")}</TableHead><TableHead>{t("aiUsagePanel.cacheRead")}</TableHead><TableHead>{t("aiUsagePanel.cacheWrite")}</TableHead><TableHead className="text-right">{t("aiUsagePanel.thisMonth2")}</TableHead></TableRow></TableHeader>
            <TableBody>
              {rows.map((row) => {
                const id = key(row.providerId, row.model);
                const used = models.find((item) => item.providerId === row.providerId && item.model === row.model);
                return (
                  <TableRow key={id}>
                    <TableCell><span className="block max-w-[14rem] truncate">{row.model}</span><span className="block text-micro text-muted-foreground">{row.providerId}</span></TableCell>
                    <TableCell><Input type="number" min={0} step="0.01" className="h-7 w-24 rounded-md border bg-background px-2" value={prices[id]?.input || ""} onChange={(event) => edit(id, "input", event.target.value)} aria-label={t("aiUsagePanel.inputPrice")} /></TableCell>
                    <TableCell><Input type="number" min={0} step="0.01" className="h-7 w-24 rounded-md border bg-background px-2" value={prices[id]?.output || ""} onChange={(event) => edit(id, "output", event.target.value)} aria-label={t("aiUsagePanel.outputPrice")} /></TableCell>
                    <TableCell><Input type="number" min={0} step="any" className="h-7 w-24 rounded-md border bg-background px-2" value={prices[id]?.cacheRead || ""} onChange={(event) => edit(id, "cacheRead", event.target.value)} aria-label={t("aiUsagePanel.cacheRead")} /></TableCell>
                    <TableCell><Input type="number" min={0} step="any" className="h-7 w-24 rounded-md border bg-background px-2" value={prices[id]?.cacheWrite || ""} onChange={(event) => edit(id, "cacheWrite", event.target.value)} aria-label={t("aiUsagePanel.cacheWrite")} /></TableCell>
                    <TableCell className="text-right tabular-nums text-muted-foreground">{used?.monthCost !== undefined ? formatCost(used.monthCost, usage.currency) : "—"}</TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>
        </>
      ) : <p className="text-xs text-muted-foreground">{t("aiUsagePanel.noUsageYet")}</p>}
    </section>
  );
}
