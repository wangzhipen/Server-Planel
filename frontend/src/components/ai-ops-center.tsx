import { useEffect, useMemo, useState } from "react";
import { Activity, BookOpen, Bot, CalendarClock, Sparkles, FileText, ListChecks, Loader2, Play, Plus, RefreshCw, Save, Search, ShieldCheck, Trash2 } from "lucide-react";
import { providerID, providerModel, v8Api } from "@/api/v8";
import { useV8Query } from "@/hooks/use-v8-query";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { AIMessageContent } from "@/components/ai-message";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { askAI, askPrompts } from "@/lib/ask-ai";
import { LoadFailed } from "@/components/load-failed";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";

type Settings = {
  alertAnalysis: boolean;
  alertMinLevel: string;
  alertSources: string[];
  cooldownMinutes: number;
  inspection: boolean;
  schedule: string;
  hour: number;
  weekday: number;
  providerId: string;
  model: string;
  channels: string[];
  notifyAnalysis: boolean;
  notifyInspection: boolean;
  learnKnowledge: boolean;
  language?: string;
  runAs?: string;
  runAsName?: string;
  lastInspectionAt?: string;
};

type Report = { id: string; kind: string; title: string; hostId?: string; source?: string; status: string; summary?: string; content: string; error?: string; tokens?: number; tools?: string[]; createdAt: string; elapsedMs?: number; feedback?: "useful" | "wrong"; feedbackNote?: string; feedbackBy?: string };
type Knowledge = { id: string; problem: string; solution: string; analysis: string; confirmed?: boolean; createdAt: string; score?: number };
type Channel = { id: string; name: string; type: string; enabled: boolean };

const sourceLabels: Record<string, [string, string]> = { monitor: ["监控告警", "Monitoring alerts"], probe: ["拨测告警", "Probe alerts"], security: ["安全事件", "Security events"], k8s: ["Kubernetes 告警", "Kubernetes alerts"], cron: ["定时任务失败", "Cron failures"], insight: ["趋势与异常", "Trends & anomalies"] };

function formatTokens(value: number) {
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`;
  if (value >= 1000) return `${(value / 1000).toFixed(1)}K`;
  return String(value);
}

function Toggle({ checked, onChange, label, hint }: { checked: boolean; onChange: (value: boolean) => void; label: string; hint?: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-2.5 text-sm">
      <Checkbox className="mt-0.5 h-4 w-4 accent-[hsl(var(--primary))]" checked={checked} onChange={(event) => onChange(event.target.checked)} />
      <span>
        <span className="font-medium">{label}</span>
        {hint && <span className="block text-xs text-muted-foreground">{hint}</span>}
      </span>
    </label>
  );
}

const field = "h-9 rounded-lg border bg-background px-2.5 text-sm";

function AutomationTab({ providers, onAsk }: { providers: Array<Record<string, unknown>>; onAsk: () => void }) {
  const { tx, t, language } = useI18n();
  const { toast } = useToast();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [channels, setChannels] = useState<Channel[]>([]);
  const [saving, setSaving] = useState(false);
  const [running, setRunning] = useState(false);
  const [lastReport, setLastReport] = useState<Report | null>(null);
  useEffect(() => {
    v8Api.call<{ settings: Settings }>("GET", "/api/v8/ai/automation").then((response) => setSettings(response.settings)).catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
    v8Api.call<{ channels: Channel[] }>("GET", "/api/v8/notifications/channels").then((response) => setChannels(response.channels || [])).catch(() => setChannels([]));
  }, [t, toast, tx]);
  if (!settings) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  const patch = (value: Partial<Settings>) => setSettings({ ...settings, ...value });
  async function save() {
    setSaving(true);
    try {
      const response = await v8Api.call<{ settings: Settings }>("PUT", "/api/v8/ai/automation", { settings: { ...settings, language } });
      setSettings(response.settings);
      toast(tx("已保存", "Saved"), tx("自动化任务将以你的账号权限运行", "Automation runs with your account's access"));
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving(false);
    }
  }
  async function runNow() {
    setRunning(true);
    setLastReport(null);
    try {
      const response = await v8Api.call<{ report: Report }>("POST", "/api/v8/ai/automation/inspection");
      setLastReport(response.report);
    } catch (error) {
      toast(tx("巡检失败", "Inspection failed"), errorMessage(error, t));
    } finally {
      setRunning(false);
    }
  }
  const weekdays = [tx("周日", "Sun"), tx("周一", "Mon"), tx("周二", "Tue"), tx("周三", "Wed"), tx("周四", "Thu"), tx("周五", "Fri"), tx("周六", "Sat")];
  return (
    <div className="space-y-5">
      <section className="space-y-3 rounded-xl border p-4">
        <div className="flex flex-wrap items-center gap-2">
          <p className="flex-1 font-medium">{tx("告警触发 AI 分析", "Analyse alerts with AI")}</p>
          <Button size="sm" variant="outline" title={tx("对照一周的指标与触发次数，给出阈值和持续时间的调整建议", "Compares a week of metrics and firings and suggests thresholds and durations")} onClick={() => { askAI({ prompt: tx("用 alert_tuning 评估现有告警规则：哪些太吵、哪些太松，给出具体的阈值和持续时间建议；没有规则时根据各主机基线建议一组初始规则。", "Use alert_tuning to review the alert rules: which are noisy or too loose, with concrete thresholds and durations; without rules, suggest a first set from each host's baseline.") }); onAsk(); }}><Sparkles className="h-3.5 w-3.5" />{tx("让 AI 评估告警阈值", "Ask AI to tune thresholds")}</Button>
        </div>
        <Toggle checked={settings.alertAnalysis} onChange={(value) => patch({ alertAnalysis: value })} label={tx("告警触发时自动做一次只读故障分析", "Run a read-only analysis when an alert fires")} hint={tx("分析在后台进行，不延迟告警本身；同一告警在冷却时间内只分析一次，最多同时进行两次。", "Runs in the background without delaying the alert; one analysis per alert per cooldown, at most two at a time.")} />
        <div className="flex flex-wrap items-center gap-3 text-sm">
          {Object.entries(sourceLabels).map(([key, label]) => (
            <label key={key} className="flex items-center gap-1.5">
              <Checkbox checked={settings.alertSources.includes(key)} onChange={(event) => patch({ alertSources: event.target.checked ? [...settings.alertSources, key] : settings.alertSources.filter((item) => item !== key) })} />
              {tx(label[0], label[1])}
            </label>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <label className="flex items-center gap-2">{tx("最低级别", "Minimum level")}
            <Select className={`w-auto ${field}`} value={settings.alertMinLevel} onChange={(event) => patch({ alertMinLevel: event.target.value })}>
              <option value="warning">{tx("警告及以上", "Warning and above")}</option>
              <option value="critical">{tx("仅严重", "Critical only")}</option>
            </Select>
          </label>
          <label className="flex items-center gap-2">{tx("冷却（分钟）", "Cooldown (min)")}
            <Input type="number" min={1} max={1440} className={`w-auto ${cn(field, "w-24")}`} value={settings.cooldownMinutes} onChange={(event) => patch({ cooldownMinutes: Number(event.target.value) })} />
          </label>
        </div>
        <Toggle checked={settings.learnKnowledge} onChange={(value) => patch({ learnKnowledge: value })} label={tx("把分析结论沉淀到知识库", "Save conclusions to the knowledge base")} hint={tx("标记为“AI 告警分析，待验证”，以后排查相似问题时会被检索到。", "Marked as unverified AI analysis; found again for similar problems.")} />
      </section>
      <section className="space-y-3 rounded-xl border p-4">
        <p className="font-medium">{tx("定时 AI 巡检", "Scheduled AI inspection")}</p>
        <Toggle checked={settings.inspection} onChange={(value) => patch({ inspection: value })} label={tx("定期生成主机健康报告", "Write a health report on a schedule")} hint={tx("覆盖主机资源、告警、安全、拨测、备份、Agent 版本与失败任务，只读不改动。", "Covers resources, alerts, security, probes, backups, Agent versions and failed tasks; read-only.")} />
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <Select className={`w-auto ${field}`} value={settings.schedule} onChange={(event) => patch({ schedule: event.target.value })}>
            <option value="daily">{tx("每天", "Daily")}</option>
            <option value="weekly">{tx("每周", "Weekly")}</option>
          </Select>
          {settings.schedule === "weekly" && (
            <Select className={`w-auto ${field}`} value={settings.weekday} onChange={(event) => patch({ weekday: Number(event.target.value) })}>
              {weekdays.map((label, index) => <option key={index} value={index}>{label}</option>)}
            </Select>
          )}
          <Select className={`w-auto ${field}`} value={settings.hour} onChange={(event) => patch({ hour: Number(event.target.value) })}>
            {Array.from({ length: 24 }, (_, hour) => <option key={hour} value={hour}>{String(hour).padStart(2, "0")}:00</option>)}
          </Select>
          <Button size="sm" variant="outline" onClick={() => void runNow()} disabled={running || !settings.runAs}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{running ? tx("巡检中（约 1-3 分钟）…", "Inspecting (1-3 min)…") : tx("立即巡检", "Inspect now")}</Button>
        </div>
        {settings.lastInspectionAt && <p className="text-xs text-muted-foreground">{tx("上次巡检：", "Last inspection: ")}{formatTimestamp(settings.lastInspectionAt)}</p>}
        {lastReport && (
          <div className="max-h-96 overflow-y-auto rounded-lg border bg-muted/20 p-3">
            <p className="mb-2 text-sm font-medium">{reportTitle(lastReport, tx)} {lastReport.status === "failed" && <Badge variant="danger">{tx("失败", "Failed")}</Badge>}</p>
            {lastReport.error ? <p className="text-sm text-destructive">{lastReport.error}</p> : null}
            <div className="ai-answer"><AIMessageContent content={lastReport.content || ""} /></div>
          </div>
        )}
      </section>
      <section className="space-y-3 rounded-xl border p-4">
        <p className="font-medium">{tx("模型与通知", "Model and notifications")}</p>
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <Select className={`w-auto ${field}`} value={settings.providerId} onChange={(event) => { const next = providers.find((item) => providerID(item) === event.target.value); patch({ providerId: event.target.value, model: providerModel(next) }); }}>
            <option value="">{tx("默认模型", "Default model")}</option>
            {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
          </Select>
          <Input className={`w-auto ${cn(field, "w-56")}`} placeholder={tx("模型（留空用接入默认）", "Model (blank = provider default)")} value={settings.model} onChange={(event) => patch({ model: event.target.value })} />
        </div>
        <Toggle checked={settings.notifyAnalysis} onChange={(value) => patch({ notifyAnalysis: value })} label={tx("把告警分析结论发送到通知渠道", "Send alert analyses to channels")} />
        <Toggle checked={settings.notifyInspection} onChange={(value) => patch({ notifyInspection: value })} label={tx("把巡检报告摘要发送到通知渠道", "Send inspection summaries to channels")} />
        <div className="flex flex-wrap gap-3 text-sm">
          {channels.length === 0 ? <span className="text-xs text-muted-foreground">{tx("还没有通知渠道，可在 系统设置 → 通知 中添加。", "No channels yet; add one under Settings → Notifications.")}</span> : channels.map((channel) => (
            <label key={channel.id} className={cn("flex items-center gap-1.5", !channel.enabled && "opacity-50")}>
              <Checkbox checked={(settings.channels || []).includes(channel.id)} onChange={(event) => patch({ channels: event.target.checked ? [...(settings.channels || []), channel.id] : (settings.channels || []).filter((item) => item !== channel.id) })} />
              {channel.name || channel.type}
            </label>
          ))}
        </div>
        <p className="text-xs text-muted-foreground">{tx("不勾选渠道时，发送给订阅了“AI 分析与巡检”事件的渠道。", "With no channel ticked, messages go to channels subscribed to AI events.")}</p>
      </section>
      <div className="flex items-center justify-between gap-3">
        <p className="text-xs text-muted-foreground">{settings.runAsName ? tx("以 {name} 的权限运行；保存后改为你的账号。", "Runs as {name}; saving switches to your account.", { name: settings.runAsName }) : tx("保存后，自动化任务以你的账号权限运行。", "After saving, automation runs with your account's access.")}</p>
        <Button onClick={() => void save()} disabled={saving}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{tx("保存", "Save")}</Button>
      </div>
    </div>
  );
}

// The panel names these reports itself; the part after the dot is a time or a kind.
const reportTitle = (report: Report, tx: (zh: string, en: string) => string) => {
  const name = report.kind === "inspection" ? "AI inspection" : report.kind === "diagnostic" ? "AI diagnosis" : "";
  if (!name) return report.title;
  const rest = report.title.split(" · ").slice(1).join(" · ");
  return tx(report.title, rest ? `${name} · ${rest}` : name);
};

const reportKinds = (tx: (zh: string, en: string) => string): Array<[string, string]> => [["", tx("全部", "All")], ["case", tx("处理记录", "Cases")], ["diagnostic", tx("诊断", "Diagnostics")], ["incident", tx("故障分析", "Incidents")], ["inspection", tx("巡检", "Inspections")], ["task", tx("定时任务", "Scheduled")]];

function reportKindLabel(kind: string, tx: (zh: string, en: string) => string) {
  return kind === "case" ? tx("处理记录", "Case") : kind === "diagnostic" ? tx("诊断", "Diagnostic") : kind === "incident" ? tx("故障", "Incident") : kind === "task" ? tx("定时任务", "Scheduled") : tx("巡检", "Inspection");
}

function reportKindVariant(report: Report) {
  return report.status === "failed" ? "danger" : report.kind === "incident" ? "warning" : report.kind === "case" ? "success" : "secondary";
}

function ReportsTab({ initialKind = "" }: { initialKind?: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [kind, setKind] = useState(initialKind);
  const [search, setSearch] = useState("");
  const reports = useV8Query(`ai-reports:${kind}`, () => v8Api.call<{ reports: Report[] }>("GET", `/api/v8/ai/reports?limit=100${kind ? `&kind=${kind}` : ""}`), [kind], { retry: 0 });
  const [selectedId, setSelectedId] = useState("");
  // Phones show the list or one report, not both.
  const [reading, setReading] = useState(false);
  const all = reports.data?.reports || [];
  const needle = search.trim().toLowerCase();
  const rows = useMemo(() => (needle ? all.filter((report) => `${report.title} ${report.summary || ""} ${report.hostId || ""}`.toLowerCase().includes(needle)) : all), [all, needle]);
  const selected = rows.find((report) => report.id === selectedId) || rows[0] || null;
  async function remove(report: Report) {
    if (!(await confirm(tx("删除这份报告？", "Delete this report?"), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/ai/reports/${encodeURIComponent(report.id)}`);
      setSelectedId("");
      setReading(false);
      reports.reload();
    } catch (error) {
      toast(tx("删除失败", "Delete failed"), errorMessage(error, t));
    }
  }
  return (
    <div className="space-y-3">
      {confirmDialog}
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <div role="tablist" aria-label={tx("报告类型", "Report type")} className="no-scrollbar flex min-w-0 gap-1 overflow-x-auto rounded-xl border bg-muted p-1">
          {reportKinds(tx).map(([value, label]) => (
            <PlainButton key={value} type="button" role="tab" aria-selected={kind === value} onClick={() => { setKind(value); setSelectedId(""); setReading(false); }} className={cn("h-8 shrink-0 rounded-lg px-3 text-xs font-medium transition-colors", kind === value ? "bg-card text-foreground shadow-elev1" : "text-muted-foreground hover:text-foreground")}>{label}</PlainButton>
          ))}
        </div>
        <label className="flex h-10 min-w-0 flex-1 items-center gap-2 rounded-xl border bg-card px-3 text-sm sm:max-w-xs">
          <Search className="h-4 w-4 shrink-0 text-muted-foreground" />
          <Input value={search} onChange={(event) => setSearch(event.target.value)} placeholder={tx("搜索标题或摘要", "Search titles and summaries")} aria-label={tx("搜索报告", "Search reports")} className="min-w-0 flex-1 bg-transparent outline-none" />
        </label>
        <Button size="icon" variant="outline" className="h-10 w-10 shrink-0 self-end sm:self-auto" onClick={() => reports.reload()} aria-label={tx("刷新", "Refresh")}><RefreshCw className={cn("h-4 w-4", reports.refreshing && "animate-spin")} /></Button>
      </div>
      <div className="grid h-[min(64vh,640px)] min-h-[360px] gap-3 md:grid-cols-[minmax(0,300px)_minmax(0,1fr)]">
        <div className={cn("min-h-0 flex-col overflow-hidden rounded-xl border bg-card", reading ? "hidden md:flex" : "flex")}>
          <p className="shrink-0 border-b px-3 py-2 text-xs text-muted-foreground">{reports.loading && !all.length ? tx("加载中…", "Loading…") : tx("共 {n} 份", "{n} reports", { n: rows.length })}</p>
          <div className="min-h-0 flex-1 space-y-1 overflow-y-auto overscroll-contain p-2">
            {reports.loading && !all.length ? <Loader2 className="m-3 h-4 w-4 animate-spin" /> : null}
            {reports.error && !all.length ? <LoadFailed onRetry={reports.reload} /> : null}
            {!reports.loading && !reports.error && !rows.length ? <p className="p-3 text-xs leading-relaxed text-muted-foreground">{needle ? tx("没有匹配的报告。", "No matching report.") : tx("还没有报告。长任务结束后可以在对话里整理成处理记录；开启告警分析或定时巡检后也会出现在这里。", "No reports yet. Write a long task up from its chat, or turn on alert analysis or inspections.")}</p> : null}
            {rows.map((report) => {
              const active = selected?.id === report.id;
              return (
                <PlainButton key={report.id} type="button" onClick={() => { setSelectedId(report.id); setReading(true); }} aria-current={active ? "true" : undefined} className={cn("block w-full rounded-lg border px-3 py-2.5 text-left transition-colors", active ? "border-primary/60 bg-accent text-accent-foreground" : "border-transparent bg-card hover:border-border hover:bg-muted")}>
                  <span className="flex min-w-0 items-center gap-2">
                    <Badge variant={reportKindVariant(report)} className="shrink-0">{reportKindLabel(report.kind, tx)}</Badge>
                    <span className="min-w-0 flex-1 truncate text-sm font-medium text-foreground">{reportTitle(report, tx)}</span>
                  </span>
                  <span className="mt-1 block truncate text-xs text-muted-foreground">{formatTimestamp(report.createdAt)}{report.tokens ? ` · ${formatTokens(report.tokens)} tokens` : ""}</span>
                  {report.summary && <span className="mt-1 line-clamp-2 block text-xs leading-relaxed text-muted-foreground">{report.summary}</span>}
                </PlainButton>
              );
            })}
          </div>
        </div>
        <div className={cn("min-h-0 min-w-0 flex-col overflow-hidden rounded-xl border bg-card", reading ? "flex" : "hidden md:flex")}>
          {selected ? (
            <>
              <div className="shrink-0 space-y-2 border-b bg-card px-4 py-3">
                <div className="flex items-start gap-2">
                  <Button size="sm" variant="ghost" className="-ml-2 h-8 shrink-0 md:hidden" onClick={() => setReading(false)}>{tx("‹ 返回", "‹ Back")}</Button>
                  <div className="min-w-0 flex-1">
                    <p className="break-words text-base font-semibold leading-snug">{reportTitle(selected, tx)}</p>
                    <div className="mt-1.5 flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                      <Badge variant={reportKindVariant(selected)}>{reportKindLabel(selected.kind, tx)}</Badge>
                      {selected.status === "failed" && <Badge variant="danger">{tx("失败", "Failed")}</Badge>}
                      <span>{formatTimestamp(selected.createdAt)}</span>
                      {selected.elapsedMs ? <span>· {tx("耗时 {n} 秒", "{n}s", { n: Math.round(selected.elapsedMs / 1000) })}</span> : null}
                      {selected.tokens ? <span>· {formatTokens(selected.tokens)} tokens</span> : null}
                    </div>
                  </div>
                  <Button size="sm" variant="ghost" className="shrink-0 text-destructive hover:bg-destructive/10" onClick={() => void remove(selected)}><Trash2 className="h-3.5 w-3.5" />{tx("删除", "Delete")}</Button>
                </div>
                {selected.tools?.length ? <div className="flex flex-wrap gap-1">{selected.tools.map((tool) => <span key={tool} className="rounded-md border bg-muted px-1.5 py-0.5 font-mono text-micro text-muted-foreground">{tool}</span>)}</div> : null}
              </div>
              <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain bg-card px-4 py-3">
                {selected.error && <p className="mb-3 rounded-lg border border-destructive/30 bg-destructive/10 p-3 text-sm text-destructive">{selected.error}</p>}
                <div className="ai-answer"><AIMessageContent content={selected.content || ""} /></div>
                <ReportFeedback key={selected.id} report={selected} onSaved={() => reports.reload()} />
              </div>
            </>
          ) : <p className="m-auto p-6 text-sm text-muted-foreground">{tx("选择一份报告查看", "Pick a report")}</p>}
        </div>
      </div>
    </div>
  );
}

// ReportFeedback: was the analysis right? Later analyses of the same alert
// are told the verdict.
function ReportFeedback({ report, onSaved }: { report: Report; onSaved: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [note, setNote] = useState(report.feedbackNote || "");
  const [busy, setBusy] = useState(false);
  async function save(feedback: "useful" | "wrong" | "") {
    setBusy(true);
    try {
      await v8Api.call("POST", `/api/v8/ai/reports/${encodeURIComponent(report.id)}/feedback`, { feedback, note: feedback ? note : "" });
      toast(feedback ? tx("已记录评价", "Feedback saved") : tx("已清除评价", "Feedback cleared"));
      onSaved();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setBusy(false);
    }
  }
  return (
    <div className="mt-4 space-y-2 border-t pt-3">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <span className="text-muted-foreground">{tx("这份分析准确吗？", "Was this analysis right?")}</span>
        <Button size="sm" variant={report.feedback === "useful" ? "default" : "outline"} disabled={busy} onClick={() => void save("useful")}>{tx("有用", "Useful")}</Button>
        <Button size="sm" variant={report.feedback === "wrong" ? "destructive" : "outline"} disabled={busy} onClick={() => void save("wrong")}>{tx("不准确", "Wrong")}</Button>
        {report.feedback && <Button size="sm" variant="ghost" disabled={busy} onClick={() => void save("")}>{tx("清除", "Clear")}</Button>}
        {report.feedbackBy && <span className="text-muted-foreground">{tx("评价人", "by")} {report.feedbackBy}</span>}
      </div>
      <Input className="h-9 w-full rounded-md border bg-background px-3 text-xs" value={note} maxLength={500} placeholder={tx("说明（可选）：实际原因是什么，下次分析会参考", "Note (optional): what the real cause was; later analyses take it into account")} onChange={(event) => setNote(event.target.value)} />
    </div>
  );
}

function KnowledgeTab() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [query, setQuery] = useState("");
  const [search, setSearch] = useState("");
  const knowledge = useV8Query(`ai-knowledge:${search}`, () => v8Api.call<{ items: Knowledge[] }>("GET", `/api/v8/ai/knowledge${search ? `?q=${encodeURIComponent(search)}` : ""}`), [search], { retry: 0 });
  const [draft, setDraft] = useState({ problem: "", analysis: "", solution: "" });
  const [adding, setAdding] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  async function add() {
    try {
      await v8Api.call("POST", "/api/v8/ai/knowledge", draft);
      setDraft({ problem: "", analysis: "", solution: "" });
      setAdding(false);
      knowledge.reload();
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    }
  }
  async function setConfirmed(item: Knowledge, confirmed: boolean) {
    await v8Api.call("POST", `/api/v8/ai/knowledge/${encodeURIComponent(item.id)}/confirm`, { confirmed }).catch((error) => toast(tx("操作失败", "Failed"), errorMessage(error, t)));
    knowledge.reload();
  }
  async function remove(item: Knowledge) {
    if (!(await confirm(tx("删除这条知识？", "Delete this entry?"), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    await v8Api.call("DELETE", `/api/v8/ai/knowledge/${encodeURIComponent(item.id)}`).catch((error) => toast(tx("删除失败", "Delete failed"), errorMessage(error, t)));
    knowledge.reload();
  }
  const rows = knowledge.data?.items || [];
  return (
    <div className="space-y-3">
      {confirmDialog}
      <p className="text-xs text-muted-foreground">{tx("AI 排查故障时会先检索这里的历史案例；故障解决后 AI 会调用 knowledge_save 沉淀，告警分析也可以自动写入。AI 写入的条目是“待确认”，核对后标记为“已确认”，检索时会优先使用。", "The assistant searches these cases before troubleshooting; it saves solved problems with knowledge_save, and alert analyses can add entries. Entries the AI writes start unconfirmed; mark them confirmed once checked and they rank first.")}</p>
      <div className="flex gap-2">
        <label className="relative flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input className={`w-auto ${cn(field, "w-full pl-8")}`} placeholder={tx("检索，例如：nginx 502、磁盘写满", "Search, e.g. nginx 502, disk full")} value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") setSearch(query.trim()); }} />
        </label>
        <Button variant="outline" onClick={() => setSearch(query.trim())}>{tx("检索", "Search")}</Button>
        <Button onClick={() => setAdding((value) => !value)}><Plus className="h-4 w-4" />{tx("新增", "Add")}</Button>
      </div>
      {adding && (
        <div className="space-y-2 rounded-xl border p-3">
          <Input className={`w-auto ${cn(field, "w-full")}`} placeholder={tx("故障现象", "Symptom")} value={draft.problem} onChange={(event) => setDraft({ ...draft, problem: event.target.value })} />
          <Textarea className="min-h-16 w-full rounded-lg border bg-background p-2.5 text-sm" placeholder={tx("原因分析", "Cause")} value={draft.analysis} onChange={(event) => setDraft({ ...draft, analysis: event.target.value })} />
          <Textarea className="min-h-16 w-full rounded-lg border bg-background p-2.5 text-sm" placeholder={tx("解决办法与验证方式", "Fix and how it was verified")} value={draft.solution} onChange={(event) => setDraft({ ...draft, solution: event.target.value })} />
          <div className="flex justify-end"><Button size="sm" onClick={() => void add()} disabled={!draft.problem.trim() || !draft.solution.trim()}><Save className="h-3.5 w-3.5" />{tx("保存", "Save")}</Button></div>
        </div>
      )}
      <div className="max-h-[460px] space-y-2 overflow-y-auto">
        {knowledge.loading && !rows.length ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
        {knowledge.error && !rows.length ? <LoadFailed onRetry={knowledge.reload} /> : null}
        {!knowledge.loading && !knowledge.error && !rows.length ? <p className="py-6 text-center text-sm text-muted-foreground">{search ? tx("没有相似案例", "No similar cases") : tx("知识库还是空的", "The knowledge base is empty")}</p> : null}
        {rows.map((item) => (
          <div key={item.id} className="group rounded-xl border p-3 text-sm">
            <div className="flex items-start gap-2">
              <p className="flex-1 font-medium">{item.problem}</p>
              {item.confirmed ? <Badge variant="success" title={tx("已由人工核对，检索时优先", "Checked by a person; ranked first in searches")}>{tx("已确认", "Confirmed")}</Badge> : <Badge variant="warning" title={tx("由 AI 总结，尚未人工核对", "Written by the AI and not yet checked")}>{tx("待确认", "Unconfirmed")}</Badge>}
              {item.score !== undefined && <Badge variant="secondary">{Math.round(item.score * 100)}%</Badge>}
              <PlainButton type="button" className="rounded p-1 text-destructive opacity-50 hover:bg-destructive/10 group-hover:opacity-100" onClick={() => void remove(item)} aria-label={tx("删除", "Delete")}><Trash2 className="h-3.5 w-3.5" /></PlainButton>
            </div>
            {/* Case write-ups carry background, steps and conclusions; long
                entries fold to a few lines until opened. */}
            {item.analysis && <p className={cn("mt-1 whitespace-pre-wrap text-xs text-muted-foreground", !expanded[item.id] && "line-clamp-3")}>{tx("分析：", "Analysis: ")}{item.analysis}</p>}
            <p className={cn("mt-1 whitespace-pre-wrap text-xs", !expanded[item.id] && "line-clamp-4")}>{tx("解决：", "Fix: ")}{item.solution}</p>
            {(item.solution.length + (item.analysis || "").length > 280 || item.solution.split("\n").length > 4) && <PlainButton type="button" className="mt-1 text-micro text-primary hover:underline" onClick={() => setExpanded((value) => ({ ...value, [item.id]: !value[item.id] }))}>{expanded[item.id] ? tx("收起", "Less") : tx("展开全部", "Show all")}</PlainButton>}
            <div className="mt-1 flex items-center gap-2 text-micro text-muted-foreground">
              <span>{formatTimestamp(item.createdAt)}</span>
              <PlainButton type="button" className="ml-auto text-primary hover:underline" onClick={() => void setConfirmed(item, !item.confirmed)}>{item.confirmed ? tx("撤销确认", "Unconfirm") : tx("核对无误，标记为已确认", "Checked, mark as confirmed")}</PlainButton>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

type HostRow = { id: string; name?: string; address?: string; connectionMode?: string };
const accessLevels: Array<{ value: string; zh: string; en: string; hint: [string, string] }> = [
  { value: "full", zh: "可修改", en: "Full", hint: ["可以查看；修改需要你确认", "Reads; changes need your approval"] },
  { value: "readonly", zh: "只读", en: "Read-only", hint: ["只能查看，任何修改都会被拒绝", "Reads only; every change is refused"] },
  { value: "off", zh: "关闭", en: "Off", hint: ["AI 完全不能访问这台主机", "The AI cannot reach this host at all"] },
];

/** Per-host AI access: full (changes with approval), read-only, or off. */
function HostAccessTab() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [hosts, setHosts] = useState<HostRow[] | null>(null);
  const [policies, setPolicies] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState("");
  useEffect(() => {
    Promise.all([v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts"), v8Api.call<{ policies: Record<string, string> }>("GET", "/api/v8/ai/host-policy")])
      .then(([hostList, policy]) => {
        setHosts(hostList.hosts || []);
        setPolicies(policy.policies || {});
      })
      .catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
  }, [t, toast, tx]);
  async function change(hostId: string, value: string) {
    const next = { ...policies, [hostId]: value };
    if (value === "full") delete next[hostId];
    setSaving(hostId);
    try {
      const response = await v8Api.call<{ policies: Record<string, string> }>("PUT", "/api/v8/ai/host-policy", { policies: next });
      setPolicies(response.policies || {});
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
    } finally {
      setSaving("");
    }
  }
  if (!hosts) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  return (
    <div className="space-y-3">
      <p className="text-xs text-muted-foreground">{tx("按主机限制 AI：生产机建议设为「只读」或「关闭」。限制对 AI 助手、诊断、自动化和外部 MCP 客户端同样生效。", "Limit the AI per host; production hosts are best read-only or off. The limit applies to the assistant, diagnostics, automation and external MCP clients.")}</p>
      {!hosts.length && <p className="text-sm text-muted-foreground">{tx("还没有主机", "No hosts yet")}</p>}
      <div className="divide-y rounded-xl border">
        {hosts.map((host) => {
          const current = policies[host.id] || "full";
          return (
            <div key={host.id} className="flex flex-wrap items-center gap-3 px-3 py-2.5">
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium">{host.name || host.address || host.id}</p>
                <p className="truncate text-xs text-muted-foreground">{host.address}{host.connectionMode ? ` · ${host.connectionMode}` : ""}</p>
              </div>
              <div role="radiogroup" aria-label={tx("AI 权限", "AI access")} className="inline-flex rounded-lg border bg-muted/40 p-0.5">
                {accessLevels.map((level) => (
                  <PlainButton key={level.value} type="button" role="radio" aria-checked={current === level.value} disabled={saving === host.id} title={tx(level.hint[0], level.hint[1])} onClick={() => current !== level.value && void change(host.id, level.value)} className={cn("h-7 rounded-md px-2.5 text-xs transition-colors", current === level.value ? (level.value === "off" ? "bg-destructive text-destructive-foreground" : level.value === "readonly" ? "bg-warning/90 text-background" : "bg-card text-foreground shadow-elev1") : "text-muted-foreground hover:text-foreground")}>
                    {tx(level.zh, level.en)}
                  </PlainButton>
                ))}
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

type RunbookAction = { title: string; command: string; check?: string; rollback?: string; timeoutSeconds?: number };
type Runbook = { id?: string; name: string; description?: string; steps: string; actions?: RunbookAction[]; updatedAt?: string };

function sampleRunbooks(tx: (zh: string, en: string) => string): Runbook[] {
  return [
    { name: tx("磁盘空间不足", "Disk almost full"), description: tx("根分区或数据盘使用率超过 85%", "Root or data volume above 85%"), steps: tx("1. df -h 与 du 找出占用最大的目录（/var/log、/var/lib/docker、/tmp、备份目录）\n2. journalctl --vacuum-size=500M 清理系统日志；清理已轮转的旧日志（*.gz、*.1）\n3. 有 Docker 时清理悬空镜像与已停止容器（docker image prune、docker container prune）\n4. 再次 df -h 确认使用率回落，列出仍然较大的目录供用户决定", "1. df -h and du to find the biggest directories (/var/log, /var/lib/docker, /tmp, backups)\n2. journalctl --vacuum-size=500M; remove rotated logs (*.gz, *.1)\n3. With Docker, prune dangling images and stopped containers\n4. df -h again and list what is still large for the user to decide") },
    { name: tx("网站 502 / 504", "Site returns 502 / 504"), description: tx("Nginx 返回网关错误", "Nginx answers with a gateway error"), steps: tx("1. 查看 Nginx error.log 最近的错误，确认上游地址和端口\n2. 检查上游服务（PHP-FPM / Node / Java 等）是否运行、端口是否在监听\n3. 查看上游服务日志与资源（内存、连接数、慢请求）\n4. 上游挂了就重启它；超时类问题适当调大 proxy_read_timeout / fastcgi_read_timeout（用 config_edit，nginx -t 校验后重载）\n5. curl 验证站点恢复", "1. Read recent errors in the Nginx error.log and confirm the upstream address and port\n2. Check that the upstream (PHP-FPM / Node / Java …) runs and listens\n3. Look at upstream logs and resources (memory, connections, slow requests)\n4. Restart a dead upstream; for timeouts raise proxy_read_timeout / fastcgi_read_timeout with config_edit (nginx -t, then reload)\n5. Verify with curl") },
    { name: tx("服务异常退出", "Service keeps failing"), description: tx("systemd 服务 failed 或反复重启", "A systemd unit is failed or restarting"), steps: tx("1. systemctl status 与 journalctl -u 查看最近 100 行日志，找出退出原因\n2. 检查配置文件语法、端口冲突、磁盘与内存\n3. 修复原因后重启服务\n4. 确认 systemctl is-active 为 active，并观察 1 分钟内没有再次退出", "1. systemctl status and the last 100 journal lines to find why it exits\n2. Check config syntax, port conflicts, disk and memory\n3. Fix the cause and restart the unit\n4. Confirm it is active and stays up for a minute") },
  ];
}

type ScheduledTask = { id?: string; name: string; prompt: string; hostId?: string; every: "daily" | "weekly" | "hours"; everyHours?: number; hour: number; minute: number; weekday: number; notify: "always" | "issues" | "never"; enabled: boolean; lastRunAt?: string; lastStatus?: string; lastSummary?: string };

const blankTask: ScheduledTask = { name: "", prompt: "", hostId: "", every: "daily", everyHours: 6, hour: 9, minute: 0, weekday: 1, notify: "issues", enabled: true };

function taskTemplates(tx: (zh: string, en: string) => string): ScheduledTask[] {
  return [
    { ...blankTask, name: tx("每日健康检查", "Daily health check"), prompt: tx("检查所有主机的磁盘、内存、负载和在线状态，以及 30 天内到期的 SSL 证书；磁盘超过 85%、证书即将到期或主机离线算问题。", "Check every host's disk, memory, load and status, and SSL certificates expiring within 30 days; disk above 85%, expiring certificates or offline hosts are problems."), hour: 9 },
    { ...blankTask, name: tx("服务与错误日志", "Services and error logs"), prompt: tx("检查各主机 failed 状态的 systemd 服务，以及最近 6 小时系统日志里的错误；有失败的服务或反复出现的错误算问题。", "Look for failed systemd units and errors in the last 6 hours of system logs on each host; failed units or repeating errors are problems."), every: "hours", everyHours: 6 },
    { ...blankTask, name: tx("每周备份核对", "Weekly backup check"), prompt: tx("核对备份策略最近一周是否都按时成功，并列出最近一次成功备份的时间；有失败或超过 2 天没有成功备份算问题。", "Confirm every backup policy succeeded on time this week and list each one's last success; failures or no success for 2 days are problems."), every: "weekly", weekday: 1, hour: 8 },
  ];
}

function TasksTab() {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [items, setItems] = useState<ScheduledTask[] | null>(null);
  const [hosts, setHosts] = useState<HostRow[]>([]);
  const [draft, setDraft] = useState<(ScheduledTask & { index: number }) | null>(null);
  const [saving, setSaving] = useState(false);
  const [running, setRunning] = useState("");
  const load = () => Promise.all([v8Api.call<{ tasks: ScheduledTask[] }>("GET", "/api/v8/ai/tasks"), v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts")])
    .then(([list, hostList]) => { setItems(list.tasks || []); setHosts(hostList.hosts || []); })
    .catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { void load(); }, []);
  const weekdays = [tx("周日", "Sun"), tx("周一", "Mon"), tx("周二", "Tue"), tx("周三", "Wed"), tx("周四", "Thu"), tx("周五", "Fri"), tx("周六", "Sat")];
  const pad = (value: number) => String(value).padStart(2, "0");
  const when = (task: ScheduledTask) => task.every === "hours" ? tx("每 {n} 小时", "Every {n} h", { n: task.everyHours || 6 }) : task.every === "weekly" ? tx("每{day} {time}", "{day} {time}", { day: weekdays[task.weekday] || "", time: `${pad(task.hour)}:${pad(task.minute)}` }) : tx("每天 {time}", "Daily {time}", { time: `${pad(task.hour)}:${pad(task.minute)}` });
  const hostLabel = (id?: string) => (id ? hosts.find((host) => host.id === id)?.name || id : tx("全部主机", "All hosts"));
  async function save(next: ScheduledTask[]) {
    setSaving(true);
    try {
      const response = await v8Api.call<{ tasks: ScheduledTask[] }>("PUT", "/api/v8/ai/tasks", { tasks: next });
      setItems(response.tasks || []);
      return true;
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
      return false;
    } finally {
      setSaving(false);
    }
  }
  async function saveDraft() {
    if (!draft || !items) return;
    const { index, ...entry } = draft;
    const next = [...items];
    if (index < 0) next.push(entry);
    else next[index] = entry;
    if (await save(next)) setDraft(null);
  }
  async function remove(index: number) {
    if (!items) return;
    if (!(await confirm(tx("删除定时任务「{name}」？", "Delete the task \"{name}\"?", { name: items[index].name }), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    await save(items.filter((_, position) => position !== index));
  }
  async function runNow(task: ScheduledTask) {
    if (!task.id) return;
    setRunning(task.id);
    try {
      await v8Api.call("POST", `/api/v8/ai/tasks/${encodeURIComponent(task.id)}/run`);
      toast(tx("已运行，报告已保存到「报告」", "Done; the report is under Reports"));
    } catch (error) {
      toast(tx("运行失败", "Run failed"), errorMessage(error, t));
    } finally {
      setRunning("");
      void load();
    }
  }
  if (!items) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  const field = "h-9 w-full rounded-md border bg-background px-3 text-sm";
  const statusBadge = (task: ScheduledTask) => {
    if (task.lastStatus === "running") return <Badge variant="secondary">{tx("运行中", "Running")}</Badge>;
    if (task.lastStatus === "issues") return <Badge variant="warning">{tx("发现问题", "Issues found")}</Badge>;
    if (task.lastStatus === "failed") return <Badge variant="danger">{tx("失败", "Failed")}</Badge>;
    if (task.lastStatus === "success") return <Badge variant="success">{tx("正常", "OK")}</Badge>;
    return null;
  };
  return (
    <div className="space-y-3">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{tx("用一句话描述要定期检查什么，AI 按计划只读执行，结果存为报告，并按设置推送到通知渠道。也可以直接在对话里说「每天 9 点帮我检查…」。", "Describe in a sentence what to check; the AI runs it read-only on schedule, stores a report and notifies as set. You can also just say \"every day at 9, check …\" in the chat.")}</p>
        <Button size="sm" onClick={() => setDraft({ ...blankTask, index: -1 })}><Plus className="h-3.5 w-3.5" />{tx("新建任务", "New task")}</Button>
      </div>
      {!items.length && !draft && (
        <div className="space-y-2 rounded-xl border border-dashed p-3">
          <p className="text-xs text-muted-foreground">{tx("从模板开始：", "Start from a template:")}</p>
          <div className="flex flex-wrap gap-1.5">
            {taskTemplates(tx).map((template) => <PlainButton key={template.name} type="button" onClick={() => setDraft({ ...template, index: -1 })} className="rounded-full bg-muted px-2.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-primary/10 hover:text-foreground">{template.name}</PlainButton>)}
          </div>
        </div>
      )}
      {draft && (
        <div className="space-y-2 rounded-xl border p-3">
          <div className="grid gap-2 sm:grid-cols-2">
            <Input className={`w-auto ${field}`} value={draft.name} maxLength={80} placeholder={tx("任务名称", "Task name")} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
            <Select aria-label={tx("检查范围", "Scope")} className={`w-auto ${field}`} value={draft.hostId || ""} onChange={(event) => setDraft({ ...draft, hostId: event.target.value })}>
              <option value="">{tx("全部主机", "All hosts")}</option>
              {hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}
            </Select>
          </div>
          <Textarea className={cn(field, "h-auto min-h-24 py-2")} value={draft.prompt} maxLength={2000} placeholder={tx("要检查什么、什么情况算问题", "What to check and what counts as a problem")} onChange={(event) => setDraft({ ...draft, prompt: event.target.value })} />
          <div className="flex flex-wrap items-center gap-2 text-sm">
            <Select aria-label={tx("频率", "Frequency")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.every} onChange={(event) => setDraft({ ...draft, every: event.target.value as ScheduledTask["every"] })}>
              <option value="daily">{tx("每天", "Daily")}</option>
              <option value="weekly">{tx("每周", "Weekly")}</option>
              <option value="hours">{tx("每隔几小时", "Every few hours")}</option>
            </Select>
            {draft.every === "weekly" && (
              <Select aria-label={tx("星期", "Weekday")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.weekday} onChange={(event) => setDraft({ ...draft, weekday: Number(event.target.value) })}>
                {weekdays.map((day, index) => <option key={day} value={index}>{day}</option>)}
              </Select>
            )}
            {draft.every === "hours" ? (
              <label className="inline-flex items-center gap-1.5">{tx("每", "Every")}<Input type="number" min={1} max={168} className={`w-auto ${cn(field, "w-20")}`} value={draft.everyHours || 6} onChange={(event) => setDraft({ ...draft, everyHours: Number(event.target.value) })} />{tx("小时", "hours")}</label>
            ) : (
              <Input type="time" aria-label={tx("时间", "Time")} className={`w-auto ${cn(field, "w-32")}`} value={`${pad(draft.hour)}:${pad(draft.minute)}`} onChange={(event) => { const [hour, minute] = event.target.value.split(":").map(Number); setDraft({ ...draft, hour: hour || 0, minute: minute || 0 }); }} />
            )}
            <Select aria-label={tx("推送", "Notify")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.notify} onChange={(event) => setDraft({ ...draft, notify: event.target.value as ScheduledTask["notify"] })}>
              <option value="issues">{tx("发现问题时推送", "Notify on problems")}</option>
              <option value="always">{tx("每次都推送", "Always notify")}</option>
              <option value="never">{tx("不推送", "Don't notify")}</option>
            </Select>
          </div>
          <div className="flex justify-end gap-2">
            <Button size="sm" variant="outline" onClick={() => setDraft(null)}>{tx("取消", "Cancel")}</Button>
            <Button size="sm" disabled={saving || !draft.name.trim() || !draft.prompt.trim()} onClick={() => void saveDraft()}><Save className="h-3.5 w-3.5" />{tx("保存", "Save")}</Button>
          </div>
        </div>
      )}
      <div className="space-y-2">
        {items.map((task, index) => (
          <div key={task.id || index} className={cn("rounded-xl border p-3", !task.enabled && "opacity-60")}>
            <div className="flex flex-wrap items-start gap-2">
              <div className="min-w-0 flex-1">
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{task.name}{statusBadge(task)}</p>
                <p className="text-xs text-muted-foreground">{when(task)} · {hostLabel(task.hostId)} · {task.notify === "always" ? tx("每次推送", "always notifies") : task.notify === "never" ? tx("不推送", "no notifications") : tx("有问题时推送", "notifies on problems")}{task.lastRunAt ? ` · ${tx("上次", "last")} ${formatTimestamp(task.lastRunAt)}` : ""}</p>
                {task.lastSummary && <p className="mt-1 line-clamp-2 text-xs">{task.lastSummary}</p>}
              </div>
              <Button size="sm" variant="outline" disabled={Boolean(running) || !task.id} onClick={() => void runNow(task)}>{running === task.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{tx("立即运行", "Run now")}</Button>
              <Button size="sm" variant="outline" disabled={saving} onClick={() => void save(items.map((item, position) => (position === index ? { ...item, enabled: !item.enabled } : item)))}>{task.enabled ? tx("暂停", "Pause") : tx("启用", "Enable")}</Button>
              <Button size="sm" variant="outline" onClick={() => setDraft({ ...task, index })}>{tx("编辑", "Edit")}</Button>
              <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={tx("删除", "Delete")} onClick={() => void remove(index)}><Trash2 className="h-3.5 w-3.5" /></Button>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

function RunbooksTab({ onRun }: { onRun: () => void }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [items, setItems] = useState<Runbook[] | null>(null);
  const [hosts, setHosts] = useState<HostRow[]>([]);
  const [draft, setDraft] = useState<(Runbook & { index: number }) | null>(null);
  const [runHost, setRunHost] = useState<Record<number, string>>({});
  const [saving, setSaving] = useState(false);
  // Approval of an executable run: the reviewed runbook and the checkbox.
  const [review, setReview] = useState<{ index: number; approved: boolean; busy: boolean } | null>(null);
  useEffect(() => {
    Promise.all([v8Api.call<{ runbooks: Runbook[] }>("GET", "/api/v8/ai/runbooks"), v8Api.call<{ hosts: HostRow[] }>("GET", "/api/v8/hosts")])
      .then(([list, hostList]) => {
        setItems(list.runbooks || []);
        setHosts(hostList.hosts || []);
      })
      .catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
  }, [t, toast, tx]);
  async function save(next: Runbook[]) {
    setSaving(true);
    try {
      const response = await v8Api.call<{ runbooks: Runbook[] }>("PUT", "/api/v8/ai/runbooks", { runbooks: next });
      setItems(response.runbooks || []);
      return true;
    } catch (error) {
      toast(tx("保存失败", "Save failed"), errorMessage(error, t));
      return false;
    } finally {
      setSaving(false);
    }
  }
  async function saveDraft() {
    if (!draft || !items) return;
    const { index, ...entry } = draft;
    const next = [...items];
    if (index < 0) next.push(entry);
    else next[index] = entry;
    if (await save(next)) setDraft(null);
  }
  async function remove(index: number) {
    if (!items) return;
    if (!(await confirm(tx("删除预案「{name}」？", "Delete runbook \"{name}\"?", { name: items[index].name }), { destructive: true, confirmLabel: tx("删除", "Delete") }))) return;
    await save(items.filter((_, position) => position !== index));
  }
  async function execute(index: number) {
    if (!items || !review) return;
    const item = items[index];
    const hostId = runHost[index] || hosts[0]?.id || "";
    setReview({ ...review, busy: true });
    try {
      await v8Api.call("POST", `/api/v8/ai/runbooks/${encodeURIComponent(item.id || "")}/run`, { hostId, steps: item.actions?.length || 0, confirm: true });
      toast(tx("预案已开始执行", "Runbook started"), tx("进度和输出在任务中心；失败时已执行的步骤会自动回滚。", "Progress and output are in the task center; on a failure the steps already run are rolled back."));
      setReview(null);
    } catch (error) {
      toast(tx("执行失败", "Run failed"), errorMessage(error, t));
      setReview({ ...review, busy: false });
    }
  }
  function run(index: number) {
    if (!items) return;
    const hostId = runHost[index] || hosts[0]?.id || "";
    if (!hostId) {
      toast(tx("请先选择主机", "Pick a host first"));
      return;
    }
    askAI({ prompt: askPrompts.runbook(items[index].name, items[index].steps), hostId });
    onRun();
  }
  if (!items) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  const field = "w-full rounded-md border bg-background px-3 py-2 text-sm";
  return (
    <div className="space-y-3">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{tx("把常见故障和例行操作写成预案：文字说明交给 AI 按情况处理（先只读确认，再把变更合成一次确认）；可执行步骤经你审批后按顺序运行，失败自动回滚，进度在任务中心。", "Write procedures for recurring incidents and chores: hand the written steps to the AI (it checks first, then asks for one confirmation), or run the executable steps after your approval - in order, rolled back on a failure, tracked in the task center.")}</p>
        {!items.length && <Button size="sm" variant="outline" disabled={saving} onClick={() => void save(sampleRunbooks(tx))}>{tx("添加示例预案", "Add examples")}</Button>}
        <Button size="sm" onClick={() => setDraft({ index: -1, name: "", description: "", steps: "" })}><Plus className="h-3.5 w-3.5" />{tx("新建预案", "New runbook")}</Button>
      </div>
      {draft && (
        <div className="space-y-2 rounded-xl border p-3">
          <Input className={`w-auto ${field}`} value={draft.name} maxLength={80} placeholder={tx("名称，例如：磁盘空间不足", "Name, e.g. Disk almost full")} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
          <Input className={`w-auto ${field}`} value={draft.description || ""} maxLength={300} placeholder={tx("适用场景（可选）", "When to use it (optional)")} onChange={(event) => setDraft({ ...draft, description: event.target.value })} />
          <Textarea className={cn(field, "min-h-32 font-mono text-xs")} value={draft.steps} maxLength={8000} placeholder={tx("给 AI 的说明（可选）：编号的步骤，检查什么、改什么、怎么验证", "Instructions for the AI (optional): numbered steps, what to check, change and verify")} onChange={(event) => setDraft({ ...draft, steps: event.target.value })} />
          <div className="space-y-2">
            <p className="text-xs font-medium">{tx("可执行步骤（按顺序执行，审批后运行；某步失败时按倒序执行已完成步骤的回滚命令）", "Executable steps (run in order after approval; when one fails, the rollback commands of the steps already run are executed newest first)")}</p>
            {(draft.actions || []).map((action, position) => {
              const update = (patch: Partial<RunbookAction>) => setDraft({ ...draft, actions: (draft.actions || []).map((entry, at) => at === position ? { ...entry, ...patch } : entry) });
              return (
                <div key={position} className="space-y-1.5 rounded-lg border bg-muted/20 p-2">
                  <div className="flex items-center gap-2">
                    <span className="num text-xs text-muted-foreground">{position + 1}</span>
                    <Input className={`w-auto ${cn(field, "h-8 py-1")}`} value={action.title} maxLength={120} placeholder={tx("步骤名称", "Step name")} onChange={(event) => update({ title: event.target.value })} />
                    <Input className={cn(field, "h-8 w-24 py-1")} type="number" min={0} max={1800} value={action.timeoutSeconds || ""} placeholder={tx("超时秒", "Timeout s")} aria-label={tx("超时秒数", "Timeout in seconds")} onChange={(event) => update({ timeoutSeconds: Number(event.target.value) || 0 })} />
                    <Button size="icon" variant="ghost" className="h-8 w-8 shrink-0" aria-label={tx("删除步骤", "Remove step")} onClick={() => setDraft({ ...draft, actions: (draft.actions || []).filter((_, at) => at !== position) })}><Trash2 className="h-3.5 w-3.5" /></Button>
                  </div>
                  <Input className={`w-auto ${cn(field, "h-8 py-1 font-mono text-xs")}`} value={action.command} maxLength={4000} placeholder={tx("命令，例如 systemctl restart nginx", "Command, e.g. systemctl restart nginx")} onChange={(event) => update({ command: event.target.value })} />
                  <div className="grid gap-1.5 sm:grid-cols-2">
                    <Input className={`w-auto ${cn(field, "h-8 py-1 font-mono text-xs")}`} value={action.check || ""} maxLength={4000} placeholder={tx("检查命令（可选，非 0 退出算失败）", "Check (optional; non-zero exit fails)")} onChange={(event) => update({ check: event.target.value })} />
                    <Input className={`w-auto ${cn(field, "h-8 py-1 font-mono text-xs")}`} value={action.rollback || ""} maxLength={4000} placeholder={tx("回滚命令（可选）", "Rollback (optional)")} onChange={(event) => update({ rollback: event.target.value })} />
                  </div>
                </div>
              );
            })}
            <Button size="sm" variant="outline" disabled={(draft.actions || []).length >= 30} onClick={() => setDraft({ ...draft, actions: [...(draft.actions || []), { title: "", command: "" }] })}><Plus className="h-3.5 w-3.5" />{tx("添加步骤", "Add step")}</Button>
          </div>
          <div className="flex justify-end gap-2">
            <Button size="sm" variant="outline" onClick={() => setDraft(null)}>{tx("取消", "Cancel")}</Button>
            <Button size="sm" disabled={saving || !draft.name.trim() || (!draft.steps.trim() && !(draft.actions || []).some((action) => action.command.trim()))} onClick={() => void saveDraft()}><Save className="h-3.5 w-3.5" />{tx("保存", "Save")}</Button>
          </div>
        </div>
      )}
      {!items.length && !draft && <p className="py-6 text-center text-sm text-muted-foreground">{tx("还没有预案", "No runbooks yet")}</p>}
      <div className="space-y-2">
        {items.map((item, index) => (
          <div key={item.id || index} className="rounded-xl border p-3">
            <div className="flex flex-wrap items-start gap-2">
              <div className="min-w-0 flex-1">
                <p className="text-sm font-medium">{item.name}</p>
                {item.description && <p className="text-xs text-muted-foreground">{item.description}</p>}
              </div>
              <Select aria-label={tx("在哪台主机执行", "Host to run on")} className="h-8 max-w-44 rounded-md border bg-background px-2 text-xs" value={runHost[index] || hosts[0]?.id || ""} onChange={(event) => setRunHost({ ...runHost, [index]: event.target.value })}>
                {hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}
              </Select>
              {!!item.actions?.length && <Button size="sm" disabled={!hosts.length || !item.id} onClick={() => setReview({ index, approved: false, busy: false })}><ListChecks className="h-3.5 w-3.5" />{tx("执行步骤", "Run steps")}</Button>}
              {!!item.steps && <Button size="sm" variant={item.actions?.length ? "outline" : "default"} disabled={!hosts.length} onClick={() => run(index)}><Play className="h-3.5 w-3.5" />{tx("交给 AI 执行", "Run with AI")}</Button>}
              <Button size="sm" variant="outline" onClick={() => setDraft({ ...item, index })}>{tx("编辑", "Edit")}</Button>
              <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={tx("删除", "Delete")} onClick={() => void remove(index)}><Trash2 className="h-3.5 w-3.5" /></Button>
            </div>
            {item.steps && <pre className="mt-2 max-h-40 overflow-auto whitespace-pre-wrap rounded-md bg-muted/40 p-2 text-xs text-muted-foreground">{item.steps}</pre>}
            {!!item.actions?.length && review?.index !== index && <p className="mt-2 text-xs text-muted-foreground">{tx("{n} 个可执行步骤：", "{n} executable steps: ", { n: item.actions.length })}{item.actions.map((action) => action.title).join(" → ")}</p>}
            {review?.index === index && item.actions && (
              <div className="mt-2 space-y-2 rounded-lg border border-warning/40 bg-warning/5 p-3">
                <p className="text-sm font-medium">{tx("审批：将在「{host}」上依次执行以下命令", "Approval: these commands run in order on \"{host}\"", { host: (() => { const host = hosts.find((entry) => entry.id === (runHost[index] || hosts[0]?.id)); return host?.name || host?.address || host?.id || ""; })() })}</p>
                <ol className="space-y-1.5 text-xs">
                  {item.actions.map((action, position) => (
                    <li key={position} className="rounded-md bg-background p-2">
                      <p className="font-medium">{position + 1}. {action.title}{action.timeoutSeconds ? ` · ${tx("超时 {s} 秒", "timeout {s}s", { s: action.timeoutSeconds })}` : ""}</p>
                      <p className="break-all font-mono">$ {action.command}</p>
                      {action.check && <p className="break-all font-mono text-muted-foreground">{tx("检查", "check")}: {action.check}</p>}
                      {action.rollback ? <p className="break-all font-mono text-muted-foreground">{tx("回滚", "rollback")}: {action.rollback}</p> : <p className="text-muted-foreground">{tx("无回滚命令", "No rollback")}</p>}
                    </li>
                  ))}
                </ol>
                <label className="flex items-start gap-2 text-xs"><Checkbox className="mt-0.5" checked={review.approved} onChange={(event) => setReview({ ...review, approved: event.target.checked })} />{tx("我已逐条检查以上命令，确认在这台主机上执行", "I have reviewed every command above and approve running them on this host")}</label>
                <div className="flex justify-end gap-2">
                  <Button size="sm" variant="outline" onClick={() => setReview(null)}>{tx("取消", "Cancel")}</Button>
                  <Button size="sm" disabled={!review.approved || review.busy} onClick={() => void execute(index)}>{review.busy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{tx("批准并执行", "Approve and run")}</Button>
                </div>
              </div>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}

type TraceStage = { stage: string; elapsedMs: number; detail?: string; requestBytes?: number; toolSchemaBytes?: number };
type Trace = { requestId: string; conversationId?: string; providerId?: string; model?: string; mode?: string; startedAt: string; outcome: string; detail?: string; totalMs: number; thinkingMs: number; toolMs: number; providerWaitMs: number; rounds: number; tools: number; retries: number; stages?: TraceStage[] };

const stageNames: Record<string, [string, string]> = {
  accepted: ["已接收", "Accepted"], context_prepare: ["准备上下文", "Preparing context"], memory_loading: ["读取记忆", "Loading memory"], provider_resolving: ["选择模型", "Selecting model"], collecting_context: ["收集面板数据", "Collecting panel data"], context_ready: ["上下文就绪", "Context ready"], capability_check: ["检查能力", "Checking capabilities"], tools_running: ["准备工具", "Preparing tools"],
  provider_request: ["请求模型", "Model request"], provider_connect: ["等待模型响应", "Waiting for the model"], provider_pool_wait: ["获取连接", "Acquiring connection"], provider_connection_reused: ["复用连接", "Connection reused"], provider_connection_ready: ["连接就绪", "Connection ready"], provider_dns_done: ["解析完成", "DNS completed"], provider_tcp_start: ["TCP连接", "TCP connect"], provider_tcp_done: ["TCP就绪", "TCP ready"], provider_tcp_failed: ["TCP失败", "TCP failed"], provider_tls_done: ["TLS就绪", "TLS ready"], provider_tls_failed: ["TLS失败", "TLS failed"], provider_request_sent: ["请求已发送", "Request sent"], provider_write_failed: ["发送失败", "Write failed"], provider_transport_retry: ["连接重试", "Transport retry"], provider_payload: ["请求大小", "Request size"], provider_dns: ["解析域名", "DNS"], provider_tls: ["TLS 握手", "TLS"], provider_ttfb: ["模型首包", "First byte"], provider_first_byte: ["模型已响应", "Model responded"], reasoning: ["开始思考", "Thinking"], first_delta: ["开始输出", "Writing"], provider_first_token: ["首个字", "First token"],
  tool_preparing: ["准备调用工具", "Preparing tool call"], tool_running: ["调用工具", "Tool call"], tool_plan: ["规划工具", "Planning tool"], tool_execute: ["执行工具", "Running tool"], verify: ["校验结果", "Verifying"],
  provider_cut_off: ["输出被截断，重试", "Cut off; retried"], provider_bad_turn: ["回复损坏，重试", "Bad reply; retried"], provider_empty_turn: ["只有思考，重试", "Reasoning only; retried"], provider_fallback: ["切换备用模型", "Backup model"], rounds_exhausted: ["工具轮次用完", "Tool rounds used up"],
  summary_degraded: ["摘要更新失败", "Summary update failed"], summary_failed: ["模型摘要失败", "Model summary failed"], memory_degraded: ["记忆不可用", "Memory unavailable"], completed: ["完成", "Completed"], done: ["结束", "Done"], error: ["出错", "Error"], failed: ["失败", "Failed"], canceled: ["已取消", "Canceled"],
};

const badStages = ["error", "failed", "provider_cut_off", "provider_bad_turn", "provider_empty_turn", "summary_degraded", "summary_failed"];

function seconds(ms: number) {
  return ms >= 1000 ? `${(ms / 1000).toFixed(1)}s` : `${ms}ms`;
}

/** Where an AI request's time went, and why it failed, by its request ID. */
function TracesTab({ initialQuery = "" }: { initialQuery?: string }) {
  const { tx } = useI18n();
  const [query, setQuery] = useState(initialQuery);
  const [search, setSearch] = useState(initialQuery);
  const [selected, setSelected] = useState<string>("");
  const traces = useV8Query(`ai-traces:${search}`, () => v8Api.call<{ traces: Trace[] }>("GET", `/api/v8/ai/traces?limit=100${search ? `&q=${encodeURIComponent(search)}` : ""}`), [search], { retry: 0 });
  const rows = traces.data?.traces || [];
  useEffect(() => {
    if (!selected && rows[0]) setSelected(rows[0].requestId);
  }, [rows, selected]);
  const detail = useV8Query(`ai-trace:${selected}`, () => (selected ? v8Api.call<{ trace: Trace }>("GET", `/api/v8/ai/traces/${encodeURIComponent(selected)}`) : Promise.resolve(undefined)), [selected], { enabled: Boolean(selected), retry: 0 });
  const trace = detail.data?.trace;
  function run() {
    setSelected("");
    setSearch(query.trim());
    traces.reload();
  }
  const outcomeBadge = (outcome: string) => <Badge variant={outcome === "success" ? "success" : outcome === "failed" ? "danger" : "secondary"}>{outcome === "success" ? tx("成功", "OK") : outcome === "failed" ? tx("失败", "Failed") : outcome === "canceled" ? tx("已取消", "Canceled") : tx("进行中", "Running")}</Badge>;
  const bar = (item: Trace) => {
    const total = Math.max(1, item.totalMs);
    const parts: Array<[number, string, string]> = [[item.thinkingMs, "bg-violet-500/70", tx("思考", "Thinking")], [item.toolMs, "bg-amber-500/70", tx("工具", "Tools")], [item.providerWaitMs, "bg-sky-500/70", tx("等待模型", "Waiting")]];
    return (
      <span className="mt-1 flex h-1.5 overflow-hidden rounded-full bg-muted" title={parts.map(([ms, , label]) => `${label} ${seconds(ms)}`).join(" · ")}>
        {parts.map(([ms, color, label]) => <span key={label} className={color} style={{ width: `${Math.min(100, (ms / total) * 100)}%` }} />)}
      </span>
    );
  };
  const figures: Array<[string, string]> = trace ? [[tx("总耗时", "Total"), seconds(trace.totalMs)], [tx("思考", "Thinking"), seconds(trace.thinkingMs)], [tx("执行工具", "Tools"), seconds(trace.toolMs)], [tx("等待模型", "Waiting"), seconds(trace.providerWaitMs)], [tx("模型轮次", "Model rounds"), String(trace.rounds)], [tx("工具调用", "Tool calls"), String(trace.tools)], [tx("自动重试", "Retries"), String(trace.retries)]] : [];
  return (
    <div className="grid min-h-[420px] gap-3 md:grid-cols-[300px_1fr]">
      <div className="flex min-h-0 flex-col gap-2">
        <div className="flex gap-1">
          <label className="relative flex-1">
            <Search className="pointer-events-none absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
            <Input className={`w-auto ${cn(field, "w-full pl-8 font-mono text-xs")}`} placeholder={tx("请求编号（报错里的 8 位即可）", "Request ID (the 8 characters an error shows)")} value={query} onChange={(event) => setQuery(event.target.value)} onKeyDown={(event) => { if (event.key === "Enter") run(); }} />
          </label>
          <Button size="icon" variant="ghost" className="h-9 w-9" onClick={run} aria-label={tx("查询", "Search")}><RefreshCw className="h-3.5 w-3.5" /></Button>
        </div>
        <p className="text-micro text-muted-foreground"><span className="mr-1 inline-block h-2 w-2 rounded-full bg-violet-500/70" />{tx("思考", "Thinking")}<span className="mx-1 ml-3 inline-block h-2 w-2 rounded-full bg-amber-500/70" />{tx("工具", "Tools")}<span className="mx-1 ml-3 inline-block h-2 w-2 rounded-full bg-sky-500/70" />{tx("等待模型", "Waiting for the model")}</p>
        <div className="max-h-[480px] space-y-1 overflow-y-auto">
          {traces.loading && !rows.length ? <Loader2 className="h-4 w-4 animate-spin" /> : null}
          {traces.error && !rows.length ? <LoadFailed onRetry={traces.reload} /> : null}
          {!traces.loading && !traces.error && !rows.length ? <p className="p-2 text-xs text-muted-foreground">{search ? tx("没有找到这个请求（只保留最近 300 个）", "Not found (the last 300 are kept)") : tx("还没有请求记录", "No requests yet")}</p> : null}
          {rows.map((item) => (
            <PlainButton key={item.requestId} type="button" onClick={() => setSelected(item.requestId)} className={cn("w-full rounded-lg border px-2.5 py-2 text-left text-xs transition", selected === item.requestId ? "border-primary/50 bg-primary/5" : "border-transparent hover:bg-muted")}>
              <span className="flex items-center gap-1.5">{outcomeBadge(item.outcome)}<code className="font-mono">{item.requestId.slice(0, 8)}</code><span className="ml-auto tabular-nums text-muted-foreground">{seconds(item.totalMs)}</span></span>
              <span className="mt-1 block truncate text-muted-foreground">{formatTimestamp(item.startedAt)}{item.model ? ` · ${item.model}` : ""}{item.tools ? ` · ${tx("{n} 次工具", "{n} tools", { n: item.tools }).replace(/^1 tools$/, "1 tool")}` : ""}</span>
              {item.detail && <span className="mt-0.5 block truncate text-destructive">{item.detail}</span>}
              {bar(item)}
            </PlainButton>
          ))}
        </div>
      </div>
      <div className="min-w-0 rounded-xl border p-4">
        {!trace && detail.error ? <LoadFailed onRetry={detail.reload} /> : !trace ? <p className="text-sm text-muted-foreground">{detail.loading ? tx("读取中…", "Loading…") : tx("选择一个请求查看", "Pick a request")}</p> : (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              {outcomeBadge(trace.outcome)}
              <code className="font-mono text-xs">{trace.requestId}</code>
              <span className="text-xs text-muted-foreground">{formatTimestamp(trace.startedAt)}{trace.model ? ` · ${trace.model}` : ""}{trace.mode ? ` · ${trace.mode}` : ""}</span>
            </div>
            {trace.detail && <p className="rounded-lg bg-destructive/10 p-2 text-sm text-destructive">{tx("失败原因：", "Reason: ")}{trace.detail}</p>}
            <div className="grid grid-cols-2 gap-2 text-xs sm:grid-cols-4">
              {figures.map(([label, value]) => (
                <div key={label} className="rounded-lg border px-2.5 py-1.5"><p className="text-muted-foreground">{label}</p><p className="font-medium tabular-nums">{value}</p></div>
              ))}
            </div>
            {trace.thinkingMs > trace.toolMs * 3 && trace.thinkingMs > 15000 && <p className="text-xs text-muted-foreground">{tx("这次大部分时间花在模型思考上。排查类任务可尝试「快速」模式；实际响应还取决于所用模型和服务。", "Most of this request was the model thinking. For troubleshooting, try Fast mode; response time also depends on the model and service.")}</p>}
            <ol className="max-h-[360px] space-y-0.5 overflow-y-auto border-l pl-3 text-xs">
              {(trace.stages || []).map((stage, index) => {
                const name = stageNames[stage.stage];
                const bad = badStages.includes(stage.stage);
                return (
                  <li key={index} className="relative flex gap-2">
                    <span className={cn("absolute -left-[17px] top-1.5 h-2 w-2 rounded-full", bad ? "bg-destructive" : "bg-primary/60")} />
                    <span className="w-14 shrink-0 tabular-nums text-muted-foreground">{seconds(stage.elapsedMs)}</span>
                    <span className={cn("min-w-0", bad && "text-destructive")}>{name ? tx(name[0], name[1]) : stage.stage}{stage.detail ? ` — ${stage.detail}` : ""}{stage.requestBytes ? ` · ${tx("请求 {n} KB", "Request {n} KB", { n: (stage.requestBytes / 1024).toFixed(1) })}` : ""}{stage.toolSchemaBytes ? ` · ${tx("工具定义 {n} KB", "Tool schemas {n} KB", { n: (stage.toolSchemaBytes / 1024).toFixed(1) })}` : ""}</span>
                  </li>
                );
              })}
            </ol>
          </div>
        )}
      </div>
    </div>
  );
}

/** Administrator view of AI automation, reports, token usage and the knowledge base. */
export function AIOpsCenter({ open, onOpenChange, providers, initialTab, traceQuery }: { open: boolean; onOpenChange: (open: boolean) => void; providers: Array<Record<string, unknown>>; initialTab?: string; traceQuery?: string }) {
  const { tx } = useI18n();
  const [tab, setTab] = useState(initialTab || "automation");
  useEffect(() => {
    if (open && initialTab) setTab(initialTab);
  }, [open, initialTab]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[92vh] max-w-5xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2"><Bot className="h-4 w-4 text-primary" />{tx("AI 运维中心", "AI operations")}</DialogTitle>
          <DialogDescription>{tx("告警分析、定时巡检与定时任务、处理报告、知识库、主机权限与预案（用量与预算在左侧边栏）。自动运行的任务只使用只读工具。", "Alert analysis, inspections and scheduled tasks, reports, knowledge, host access and runbooks (usage is in the sidebar). Automated runs use read-only tools only.")}</DialogDescription>
        </DialogHeader>
        {open && (
          <Tabs value={tab} onValueChange={setTab}>
            <TabsList className="h-auto flex-wrap justify-start gap-y-1">
              <TabsTrigger value="automation"><Bot className="h-3.5 w-3.5" />{tx("自动化", "Automation")}</TabsTrigger>
              <TabsTrigger value="reports"><FileText className="h-3.5 w-3.5" />{tx("报告", "Reports")}</TabsTrigger>
              <TabsTrigger value="traces"><Activity className="h-3.5 w-3.5" />{tx("请求追踪", "Request traces")}</TabsTrigger>
              <TabsTrigger value="knowledge"><BookOpen className="h-3.5 w-3.5" />{tx("知识库", "Knowledge")}</TabsTrigger>
              <TabsTrigger value="hosts"><ShieldCheck className="h-3.5 w-3.5" />{tx("主机权限", "Host access")}</TabsTrigger>
              <TabsTrigger value="tasks"><CalendarClock className="h-3.5 w-3.5" />{tx("定时任务", "Scheduled")}</TabsTrigger>
              <TabsTrigger value="runbooks"><ListChecks className="h-3.5 w-3.5" />{tx("预案", "Runbooks")}</TabsTrigger>
            </TabsList>
            <TabsContent value="automation"><AutomationTab providers={providers} onAsk={() => onOpenChange(false)} /></TabsContent>
            <TabsContent value="reports"><ReportsTab initialKind={initialTab === "reports" ? "case" : ""} /></TabsContent>
            <TabsContent value="traces"><TracesTab key={traceQuery || ""} initialQuery={traceQuery} /></TabsContent>
            <TabsContent value="knowledge"><KnowledgeTab /></TabsContent>
            <TabsContent value="hosts"><HostAccessTab /></TabsContent>
            <TabsContent value="tasks"><TasksTab /></TabsContent>
            <TabsContent value="runbooks"><RunbooksTab onRun={() => onOpenChange(false)} /></TabsContent>
          </Tabs>
        )}
      </DialogContent>
    </Dialog>
  );
}
