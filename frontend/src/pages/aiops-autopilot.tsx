import { ErrorNotice } from "@/components/error-notice";
import { withoutHostSuffix } from "@/lib/alert-title";
import { LoadingState } from "@/components/ui/states";
import "@/i18n/pages/autonomy";
import { useEffect, useState } from "react";
import { BellRing, ChevronRight, Link2, Loader2, Moon, Save, Send, ShieldCheck, Sparkles, Sunrise, Siren } from "lucide-react";

import { v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { useToast } from "@/components/ui/toast";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { errorMessage } from "@/errors";
import { useI18n } from "@/i18n";
import { formatTokens } from "@/components/ai-usage-panel";
import { useHostMeta } from "@/components/host-groups";
import { cn } from "@/lib/utils";
import { DEFAULT_WEEKLY, WeeklyReportCard, type WeeklySettings } from "@/pages/aiops-weekly";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { EscalationLevels, type EscalationLevel } from "@/pages/alert-tuning";
import { bilingualText } from "@/pages/task-format";
import { LadderDrawer, LadderHints, LadderLine, LadderName, LadderScope, LadderSettingsBlock, useLadder, type LadderSettings } from "@/pages/aiops-trust-ladder";
import { HandoverSettingsBlock, type HandoverSettings } from "@/pages/duty-handover-settings";
import "@/i18n/pages/inspection-fixes";

type BriefItem = { kind: string; level: string; title: string; detail?: string; hostId?: string; eventId?: string };
type Brief = { score: number; state: "calm" | "attention" | "trouble"; items: BriefItem[]; overnight: string[]; firing: number; generatedAt: string; ai?: { used: number; budget: number } };
type Autonomy = { actions: Record<string, string>; hosts: string[]; maxPerHour?: number; categoryHosts?: Record<string, string[]>; ladder?: LadderSettings };
type Settings = { brief: { enabled: boolean; hour: number; channels: string[] }; handover?: HandoverSettings; weekly?: WeeklySettings; quiet: { enabled: boolean; start: string; end: string }; escalation?: { enabled: boolean; minutes: number; channels: string[]; warnings: boolean; more?: EscalationLevel[] }; autonomy: Autonomy; panelUrl: string; profile?: string; lastBriefAt?: string };
type Template = { id: string; name: string; description: string; category: string; steps: number };
type Channel = { id: string; name: string; type?: string; enabled?: boolean };
type HostOption = { id: string; name?: string; address?: string };

/** Where an item of the brief leads. */
function itemPath(item: BriefItem) {
  switch (item.kind) {
    case "alert":
      return item.eventId ? `/alerts?event=${encodeURIComponent(item.eventId)}` : "/alerts";
    case "disk":
      return item.hostId ? `/hosts/${encodeURIComponent(item.hostId)}` : "/alerts";
    case "cert":
      return "/websites";
    case "task":
      return "/tasks";
    case "slo":
      return "/probe";
    case "capacity":
      return "/alerts?tab=insights";
    case "knowledge":
      return "/ai?ops=knowledge";
    case "ai":
      return "/ai";
    default:
      return "/hosts";
  }
}

const stateTone = { calm: "text-success", attention: "text-warning", trouble: "text-destructive" } as const;
const levelDot: Record<string, string> = { critical: "bg-destructive", warning: "bg-warning", info: "bg-muted-foreground/50" };

/** The brief in a few words, for the line above the servers. */
export function BriefStatus({ onClick }: { onClick: () => void }) {
  const { t, tx } = useI18n();
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const result = useV8Query<{ brief?: Brief }>((signal) => v8Api.call("GET", "/api/v8/aiops/brief", undefined, { signal }), [], { passSignal: true, enabled: session.data?.user?.role === "admin", staleWhileRevalidate: true, dedupKey: "aiops-brief" });
  const brief = result.data?.brief;
  if (session.data?.user?.role !== "admin" || !brief) return null;
  return <PlainButton type="button" onClick={onClick} title={tx("查看今日简报", "See today's brief")} className="flex shrink-0 items-center gap-1.5 hover:text-primary">
    <Sunrise className="h-3.5 w-3.5 text-primary" />{tx("今日简报", "Today's brief")}
    <span className={cn("num font-semibold", stateTone[brief.state])} title={t("inspectionFixes.scopeBriefScore")}>{tx("{n} 分", "{n}/100", { n: brief.score })}</span>
  </PlainButton>;
}

/** BriefCard: the panel in one look — health score, the few things worth a look today and what happened without you. Administrators only. */
export function BriefCard({ onNavigate }: { onNavigate: (path: string) => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [showAll, setShowAll] = useState(false);
  const [sending, setSending] = useState(false);
  const session = useV8Query((signal) => v8Api.getCurrentSession({ signal }), [], { passSignal: true, dedupKey: "current-session" });
  const isAdmin = session.data?.user?.role === "admin";
  const result = useV8Query<{ brief?: Brief }>((signal) => v8Api.call("GET", "/api/v8/aiops/brief", undefined, { signal }), [], { passSignal: true, enabled: isAdmin, staleWhileRevalidate: true, dedupKey: "aiops-brief" });
  const brief = result.data?.brief;
  if (!isAdmin || !brief) return null;
  const stateText = { calm: tx("一切正常", "All good"), attention: tx("需要关注", "Worth a look"), trouble: tx("有严重问题", "Something is wrong") }[brief.state];
  const items = showAll ? brief.items : brief.items.slice(0, 3);
  async function send() {
    setSending(true);
    try {
      const response = await v8Api.call<{ sent?: number }>("POST", "/api/v8/aiops/brief/send");
      toast(response.sent ? tx("已推送", "Sent") : tx("没有可用的通知渠道", "No channel to send to"), response.sent ? tx("简报已发到 {n} 个渠道", "The brief went to {n} channels", { n: response.sent }) : tx("在「系统设置 → 通知」里添加渠道并订阅 AI 消息", "Add a channel under Settings → Notifications and subscribe it to AI messages"));
    } catch (error) {
      toast(tx("推送失败", "Could not send"), errorMessage(error, t));
    } finally {
      setSending(false);
    }
  }
  return (
    <section aria-label={tx("今日简报", "Today's brief")} className={cn("min-w-0 rounded-2xl border bg-card p-4 shadow-sm", brief.state === "trouble" && "border-destructive/40 bg-destructive/[0.03]")}>
      <div className="flex flex-wrap items-center gap-4">
        <div className="flex items-center gap-3">
          <div className={cn("grid h-10 w-10 shrink-0 place-items-center rounded-full border-[3px] num text-sm font-semibold", brief.state === "calm" ? "border-success/40" : brief.state === "attention" ? "border-warning/40" : "border-destructive/40")} aria-label={tx("健康分 {n}", "Health score {n}", { n: brief.score })}>{brief.score}</div>
          <div>
            <p className="flex items-center gap-1.5 text-sm font-semibold"><Sunrise className="h-4 w-4 text-primary" />{tx("今日简报", "Today's brief")}</p>
            <p className={cn("text-sm", stateTone[brief.state])}>{stateText}{brief.items.length ? tx(" · {n} 件事值得看看", " · {n} things worth a look", { n: brief.items.length }) : ""}</p>
          </div>
        </div>
        <div className="ml-auto flex gap-2">
          {brief.state === "trouble" && brief.items[0] && <Button size="sm" variant="destructive" onClick={() => onNavigate(itemPath(brief.items[0]))}>{tx("去处理", "Deal with it")}</Button>}
          <Button size="sm" variant="ghost" onClick={() => void send()} disabled={sending} title={tx("把这份简报推送到通知渠道", "Send this brief to your channels")}>{sending ? <Loader2 className="h-4 w-4 animate-spin" /> : <Send className="h-4 w-4" />}{tx("推送", "Send")}</Button>
          <Button size="sm" variant="ghost" onClick={() => onNavigate("/alerts?tab=autopilot")}>{tx("设置", "Settings")}</Button>
        </div>
      </div>
      {brief.items.length > 0 ? (
        <ul className="mt-3 divide-y rounded-xl border">
          {items.map((item, index) => (
            <li key={`${item.kind}-${index}`}>
              <PlainButton type="button" className="flex w-full items-center gap-3 px-3 py-2 text-left hover:bg-muted/40" onClick={() => onNavigate(itemPath(item))}>
                <span className={cn("h-2 w-2 shrink-0 rounded-full", levelDot[item.level] || levelDot.info)} aria-hidden />
                <span className="min-w-0 flex-1"><span className="block truncate text-sm">{bilingualText(withoutHostSuffix(item.title, item.detail))}</span>{item.detail && <span className="block truncate text-xs text-muted-foreground">{bilingualText(item.detail)}</span>}</span>
                <ChevronRight className="h-4 w-4 shrink-0 text-muted-foreground" />
              </PlainButton>
            </li>
          ))}
          {brief.items.length > 3 && <li><PlainButton type="button" className="w-full px-3 py-1.5 text-xs text-primary hover:underline" onClick={() => setShowAll((value) => !value)}>{showAll ? tx("收起", "Show fewer") : tx("另外 {n} 项", "{n} more", { n: brief.items.length - 3 })}</PlainButton></li>}
        </ul>
      ) : <p className="mt-3 text-sm text-muted-foreground">{tx("今天没有需要你处理的事。", "Nothing needs you today.")}</p>}
      {brief.ai && brief.ai.used > 0 && <AIUsageLine used={brief.ai.used} budget={brief.ai.budget} />}
      {brief.overnight.length > 0 && (
        <div className="mt-3 space-y-1 text-xs text-muted-foreground">
          <p className="font-medium text-foreground/80">{tx("过去 24 小时面板替你做了什么", "What the panel did in the last 24 hours")}</p>
          {brief.overnight.map((line, index) => <p key={index} className="flex gap-1.5"><Sparkles className="mt-0.5 h-3 w-3 shrink-0 text-primary" />{bilingualText(line)}</p>)}
        </div>
      )}
    </section>
  );
}

/** This month's AI tokens, against the budget when there is one. */
function AIUsageLine({ used, budget }: { used: number; budget: number }) {
  const { tx } = useI18n();
  const percent = budget > 0 ? Math.min(100, Math.round((used * 100) / budget)) : 0;
  const tokens = formatTokens;
  return (
    <div className="mt-3 flex items-center gap-2 text-xs text-muted-foreground">
      <span className="shrink-0">{tx("AI 本月用量", "AI this month")}</span>
      {budget > 0 && <span className="h-1.5 w-28 overflow-hidden rounded-full bg-muted"><span className={cn("block h-full rounded-full", percent >= 100 ? "bg-destructive" : percent >= 80 ? "bg-warning" : "bg-primary/70")} style={{ width: `${percent}%` }} /></span>}
      <span className="num">{budget > 0 ? `${tokens(used)} / ${tokens(budget)}` : tokens(used)}</span>
    </div>
  );
}

const hours = Array.from({ length: 24 }, (_, hour) => hour);

/** AutopilotSettings: the daily brief, quiet hours and which fixes the panel may run by itself. */
export function AutopilotSettings({ hosts, hostName }: { hosts: HostOption[]; hostName: (id?: string) => string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const result = useV8Query<{ settings?: Settings; templates?: Template[]; suggestedPanelUrl?: string }>((signal) => v8Api.call("GET", "/api/v8/aiops/settings", undefined, { signal }), [], { passSignal: true, dedupKey: "aiops-settings" });
  const channels = useV8Query<{ channels?: Channel[] }>((signal) => v8Api.call("GET", "/api/v8/notifications/channels", undefined, { signal }), [], { passSignal: true, dedupKey: "notification-channels" });
  const [draft, setDraft] = useState<Settings | null>(null);
  const [busy, setBusy] = useState(false);
  const meta = useHostMeta();
  const ladder = useLadder();
  const [ladderOpen, setLadderOpen] = useState<string | null>(null);
  useEffect(() => {
    // A panel address never set starts as the one this browser uses.
    if (result.data?.settings && !draft) setDraft({ ...result.data.settings, panelUrl: result.data.settings.panelUrl || result.data.suggestedPanelUrl || "" });
  }, [result.data, draft]);
  const templates = result.data?.templates || [];
  if (result.error) return <ErrorNotice error={result.error} onRetry={result.reload} compact />;
  if (!draft) return <LoadingState />;
  const set = (change: (value: Settings) => Settings) => setDraft((value) => value ? change(structuredClone(value)) : value);
  const autoCount = Object.values(draft.autonomy.actions).filter((value) => value === "auto").length;
  const dryCount = Object.values(draft.autonomy.actions).filter((value) => value === "dryrun").length;
  async function save() {
    if (!draft) return;
    setBusy(true);
    try {
      const response = await v8Api.call<{ settings: Settings }>("PUT", "/api/v8/aiops/settings", draft);
      setDraft(response.settings);
      ladder.reload();
      toast(tx("已保存", "Saved"), tx("新设置立即生效", "The new settings apply now"));
    } catch (error) {
      toast(tx("保存失败", "Could not save"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  const field = "h-9 rounded-md border bg-background px-2 text-sm";
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Sunrise className="h-4 w-4 text-primary" />{tx("每日简报", "Daily brief")}</CardTitle>
          <CardDescription>{tx("每天固定时间推送一份简报：健康分、今天要注意的事、过去 24 小时面板替你做了什么。首页始终显示最新的简报。", "Once a day: the health score, what is worth a look today and what the panel did in the last 24 hours. The dashboard always shows the latest.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          <label className="flex flex-wrap items-center gap-2 text-sm"><Checkbox checked={draft.brief.enabled} onChange={(event) => set((value) => { value.brief.enabled = event.target.checked; return value; })} />{tx("每天", "Every day at")}
            <Select className={`w-auto ${field}`} value={draft.brief.hour} disabled={!draft.brief.enabled} onChange={(event) => set((value) => { value.brief.hour = Number(event.target.value); return value; })}>{hours.map((hour) => <option key={hour} value={hour}>{String(hour).padStart(2, "0")}:00</option>)}</Select>
            {tx("推送简报", "send the brief")}
          </label>
          <div className="space-y-1.5">
            <p className="text-xs text-muted-foreground">{tx("推送到（不选则发到所有订阅了 AI 消息的渠道）", "Send to (none picked: every channel subscribed to AI messages)")}</p>
            <div className="flex flex-wrap gap-2">
              {(channels.data?.channels || []).map((channel) => (
                <label key={channel.id} className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm"><Checkbox checked={draft.brief.channels.includes(channel.id)} onChange={(event) => set((value) => { value.brief.channels = event.target.checked ? [...value.brief.channels, channel.id] : value.brief.channels.filter((id) => id !== channel.id); return value; })} />{channel.name}</label>
              ))}
              {!channels.data?.channels?.length && <p className="text-sm text-muted-foreground">{tx("还没有通知渠道，在「系统设置 → 通知」里添加。", "No channels yet; add one under Settings → Notifications.")}</p>}
            </div>
          </div>
          <HandoverSettingsBlock value={draft.handover} onChange={(next) => set((value) => { value.handover = next; return value; })} />
        </CardContent>
      </Card>

      <WeeklyReportCard value={draft.weekly || DEFAULT_WEEKLY} channels={channels.data?.channels || []} onChange={(next) => set((value) => { value.weekly = next; return value; })} />

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Link2 className="h-4 w-4 text-primary" />{tx("通知里的链接", "Links in messages")}</CardTitle>
          <CardDescription>{tx("告警通知末尾会带一个“打开处理”链接，在手机上点开就是这条告警和它的处置建议（需要先登录）。填你平时打开面板用的地址。", "Alert messages end with an Open link to the alert and what to do about it (after signing in). Use the address you open the panel at.")}</CardDescription>
        </CardHeader>
        <CardContent>
          <Input className="h-9 w-full max-w-md rounded-md border bg-background px-3 text-sm font-mono" value={draft.panelUrl} onChange={(event) => set((value) => { value.panelUrl = event.target.value; return value; })} placeholder="https://panel.example.com" />
          <p className="mt-1 text-xs text-muted-foreground">{tx("留空则通知里不带链接。", "Leave empty for no links.")}</p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Moon className="h-4 w-4 text-primary" />{tx("免打扰时段", "Quiet hours")}</CardTitle>
          <CardDescription>{tx("这段时间只推送严重告警；其他告警照常记录，写进第二天的简报。", "Only critical alerts are sent in this window; the rest are recorded and go into the next brief.")}</CardDescription>
        </CardHeader>
        <CardContent>
          <label className="flex flex-wrap items-center gap-2 text-sm"><Checkbox checked={draft.quiet.enabled} onChange={(event) => set((value) => { value.quiet.enabled = event.target.checked; return value; })} />{tx("从", "From")}
            <Input type="time" className={`w-auto ${field}`} value={draft.quiet.start} disabled={!draft.quiet.enabled} onChange={(event) => set((value) => { value.quiet.start = event.target.value; return value; })} />
            {tx("到", "to")}
            <Input type="time" className={`w-auto ${field}`} value={draft.quiet.end} disabled={!draft.quiet.enabled} onChange={(event) => set((value) => { value.quiet.end = event.target.value; return value; })} />
            <span className="text-xs text-muted-foreground">{tx("（结束早于开始表示到第二天）", "(an end before the start means the next day)")}</span>
          </label>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><Siren className="h-4 w-4 text-primary" />{tx("超时升级", "Escalation")}</CardTitle>
          <CardDescription>{tx("告警发出后一直没人确认，就再发一次到这里选的渠道（比如电话、短信或另一个人的群），最多升级三级。免打扰时段内只升级严重告警。", "An alert nobody acknowledges is sent again to the channels picked here (a phone call, SMS or someone else's group), up to three levels. In quiet hours only critical ones escalate.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-3">
          {(() => {
            const escalation = draft.escalation || { enabled: false, minutes: 15, channels: [], warnings: false };
            const change = (patch: Partial<typeof escalation>) => set((value) => { value.escalation = { ...escalation, ...patch }; return value; });
            return <>
              <label className="flex flex-wrap items-center gap-2 text-sm"><Checkbox checked={escalation.enabled} onChange={(event) => change({ enabled: event.target.checked })} />{tx("发出", "Escalate when unacknowledged")}
                <Input type="number" min={5} max={1440} className={`${field} w-20`} value={escalation.minutes} disabled={!escalation.enabled} onChange={(event) => change({ minutes: Number(event.target.value) })} />
                {tx("分钟后仍未确认就升级", "minutes after it was sent")}
              </label>
              <label className="flex items-center gap-2 text-sm"><Checkbox checked={escalation.warnings} disabled={!escalation.enabled} onChange={(event) => change({ warnings: event.target.checked })} />{tx("警告级别也升级（默认只升级严重告警）", "Escalate warnings too (critical only by default)")}</label>
              <div className="space-y-1.5">
                <p className="text-xs text-muted-foreground">{tx("升级到（至少选一个）", "Escalate to (pick at least one)")}</p>
                <div className="flex flex-wrap gap-2">
                  {(channels.data?.channels || []).map((channel) => (
                    <label key={channel.id} className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm"><Checkbox disabled={!escalation.enabled} checked={escalation.channels.includes(channel.id)} onChange={(event) => change({ channels: event.target.checked ? [...escalation.channels, channel.id] : escalation.channels.filter((id) => id !== channel.id) })} />{channel.name}</label>
                  ))}
                  {!channels.data?.channels?.length && <p className="text-sm text-muted-foreground">{tx("还没有通知渠道，在「系统设置 → 通知」里添加。", "No channels yet; add one under Settings → Notifications.")}</p>}
                </div>
                {escalation.enabled && !escalation.channels.length && <p className="text-xs text-amber-600 dark:text-amber-400">{tx("没有选择渠道，升级不会生效。", "No channel is picked, so nothing escalates.")}</p>}
              </div>
              <EscalationLevels first={escalation.minutes} levels={escalation.more || []} channels={channels.data?.channels || []} disabled={!escalation.enabled} onChange={(more) => change({ more })} />
            </>;
          })()}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2"><ShieldCheck className="h-4 w-4 text-primary" />{tx("自动处置", "Automatic fixes")}{autoCount > 0 && <Badge variant="warning">{tx("{n} 类已开启", "{n} on", { n: autoCount })}</Badge>}{dryCount > 0 && <Badge variant="secondary">{t("autonomy.dryRunCount", { n: dryCount })}</Badge>}</CardTitle>
          <CardDescription>{tx("告警触发时，面板可以自己运行对应的内置预案，做完确认告警是否恢复，并通知你结果。只对下面勾选的主机生效；同一台主机上的同一种处置 6 小时内只自动做一次。", "When an alert fires, the panel can run the matching built-in runbook itself, check that the alert clears and tell you. Only on the hosts ticked below, and the same fix runs by itself at most once in 6 hours per host.")}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <ul className="divide-y rounded-xl border">
            {templates.map((template) => (
              <li key={template.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
                <div className="min-w-0 flex-1 basis-64">
                  <LadderName name={template.name} onOpen={() => setLadderOpen(template.category)} />
                  <p className="text-xs text-muted-foreground">{template.description} · {tx("{n} 步", "{n} steps", { n: template.steps })}</p>
                  <LadderLine track={ladder.tracks[template.category]} />
                  <LadderScope own={Boolean(draft.autonomy.categoryHosts?.[template.category])} hosts={draft.autonomy.categoryHosts?.[template.category]} hostName={hostName} />
                </div>
                <div className="flex overflow-hidden rounded-md border text-xs" role="radiogroup" aria-label={template.name}>
                  {(["suggest", "dryrun", "auto"] as const).map((mode) => (
                    <PlainButton key={mode} type="button" role="radio" title={mode === "dryrun" ? t("autonomy.dryRunTitle") : undefined} aria-checked={draft.autonomy.actions[template.category] === mode} className={cn("px-3 py-1.5", draft.autonomy.actions[template.category] === mode ? (mode === "auto" ? "bg-warning/20 font-medium" : "bg-muted font-medium") : "hover:bg-muted/50")} onClick={() => set((value) => { value.autonomy.actions[template.category] = mode; return value; })}>
                      {mode === "auto" ? tx("自动执行并通知", "Run and tell me") : mode === "dryrun" ? t("autonomy.dryRun") : tx("只建议", "Suggest only")}
                    </PlainButton>
                  ))}
                </div>
                <div className="basis-full space-y-1.5 empty:hidden">
                  <LadderHints track={ladder.tracks[template.category]} name={template.name} hostName={hostName} onEvidence={() => setLadderOpen(template.category)} onStepped={(settings) => { setDraft(settings as Settings); ladder.reload(); }} />
                </div>
              </li>
            ))}
          </ul>
          <LadderDrawer category={ladderOpen} name={templates.find((item) => item.category === ladderOpen)?.name || ""} hostName={hostName} onClose={() => setLadderOpen(null)} />
          <LadderSettingsBlock profile={draft.profile || "personal"} value={draft.autonomy.ladder || {}} onProfile={(profile) => set((value) => { value.profile = profile; return value; })} onChange={(next) => set((value) => { value.autonomy.ladder = next; return value; })} />
          <p className="rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">{t("autonomy.limits")}</p>
          <label className="flex flex-wrap items-center gap-2 text-sm">
            {t("autonomy.maxPerHour")}
            <Input type="number" min={1} max={10} className="h-8 w-20" value={draft.autonomy.maxPerHour || 3} onChange={(event) => set((value) => { value.autonomy.maxPerHour = Math.min(10, Math.max(1, Number(event.target.value) || 3)); return value; })} />
            {t("autonomy.times")}
          </label>
          <div className="space-y-1.5">
            <p className="flex items-center gap-1.5 text-sm font-medium"><BellRing className="h-4 w-4 text-muted-foreground" />{tx("允许自动处置的主机", "Hosts the panel may fix by itself")}</p>
            <p className="text-xs text-muted-foreground">{tx("生产机建议不勾选，让它们始终先问你。", "Leave production hosts unticked so they always ask first.")}</p>
            {meta.groups.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                <span className="text-xs text-muted-foreground">{tx("按分组：", "By group:")}</span>
                {meta.groups.map((group) => {
                  const members = hosts.filter((host) => meta.byHost.get(host.id)?.group?.id === group.id).map((host) => host.id);
                  if (!members.length) return null;
                  const all = members.every((id) => draft.autonomy.hosts.includes(id));
                  const some = !all && members.some((id) => draft.autonomy.hosts.includes(id));
                  return (
                    <PlainButton key={group.id} type="button" aria-pressed={all} title={all ? tx("取消这个分组的全部主机", "Untick every host in this group") : tx("勾选这个分组的全部主机", "Tick every host in this group")} className={cn("rounded-full border px-2.5 py-0.5 text-xs", all ? "border-primary bg-primary/10 text-primary" : some ? "border-primary/40" : "hover:bg-muted/50")} onClick={() => set((value) => { value.autonomy.hosts = all ? value.autonomy.hosts.filter((id) => !members.includes(id)) : [...new Set([...value.autonomy.hosts, ...members])]; return value; })}>
                      {group.name} <span className="num text-muted-foreground">{members.filter((id) => draft.autonomy.hosts.includes(id)).length}/{members.length}</span>
                    </PlainButton>
                  );
                })}
              </div>
            )}
            <div className="flex flex-wrap gap-2">
              {hosts.map((host) => (
                <label key={host.id} className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-sm"><Checkbox checked={draft.autonomy.hosts.includes(host.id)} onChange={(event) => set((value) => { value.autonomy.hosts = event.target.checked ? [...value.autonomy.hosts, host.id] : value.autonomy.hosts.filter((id) => id !== host.id); return value; })} />{hostName(host.id)}</label>
              ))}
            </div>
          </div>
        </CardContent>
      </Card>

      <div className="flex justify-end">
        <Button onClick={() => void save()} disabled={busy}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{tx("保存", "Save")}</Button>
      </div>
    </div>
  );
}
