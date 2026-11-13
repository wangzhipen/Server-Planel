// Automation settings: what the assistant may do on its own.
import { useEffect, useState } from "react";
import { Sparkles, Loader2, Play, Save } from "lucide-react";
import { providerID, providerModel, v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { AIMessageContent } from "@/components/ai-message";
import { ReportActions } from "@/components/ai-ops/report-findings";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { askAI } from "@/lib/ask-ai";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { type Channel, field, type Report, type Settings, sourceLabels, Toggle } from "@/components/ai-ops/shared";
import { reportTitle } from "@/components/ai-ops/reports-tab";

export function AutomationTab({ providers, onAsk }: { providers: Array<Record<string, unknown>>; onAsk: () => void }) {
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
            <ReportActions report={lastReport} />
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
