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
import "@/i18n/pages/automation-tab";

export function AutomationTab({ providers, onAsk }: { providers: Array<Record<string, unknown>>; onAsk: () => void }) {
  const { tx, t, language } = useI18n();
  const { toast } = useToast();
  const [settings, setSettings] = useState<Settings | null>(null);
  const [channels, setChannels] = useState<Channel[]>([]);
  const [saving, setSaving] = useState(false);
  const [running, setRunning] = useState(false);
  const [lastReport, setLastReport] = useState<Report | null>(null);
  useEffect(() => {
    v8Api.call<{ settings: Settings }>("GET", "/api/v8/ai/automation").then((response) => setSettings(response.settings)).catch((error) => toast(t("automationTab.loadFailed"), errorMessage(error, t)));
    v8Api.call<{ channels: Channel[] }>("GET", "/api/v8/notifications/channels").then((response) => setChannels(response.channels || [])).catch(() => setChannels([]));
  }, [t, toast, tx]);
  if (!settings) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  const patch = (value: Partial<Settings>) => setSettings({ ...settings, ...value });
  async function save() {
    setSaving(true);
    try {
      const response = await v8Api.call<{ settings: Settings }>("PUT", "/api/v8/ai/automation", { settings: { ...settings, language } });
      setSettings(response.settings);
      toast(t("automationTab.saved"), t("automationTab.automationRunsWithYour"));
    } catch (error) {
      toast(t("automationTab.saveFailed"), errorMessage(error, t));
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
      toast(t("automationTab.inspectionFailed"), errorMessage(error, t));
    } finally {
      setRunning(false);
    }
  }
  const weekdays = [t("automationTab.sun"), t("automationTab.mon"), t("automationTab.tue"), t("automationTab.wed"), t("automationTab.thu"), t("automationTab.fri"), t("automationTab.sat")];
  return (
    <div className="space-y-5">
      <section className="space-y-3 rounded-xl border p-4">
        <div className="flex flex-wrap items-center gap-2">
          <p className="flex-1 font-medium">{t("automationTab.analyseAlertsWithAi")}</p>
          <Button size="sm" variant="outline" title={t("automationTab.comparesAWeekOf")} onClick={() => { askAI({ prompt: t("automationTab.useAlertTuningTo") }); onAsk(); }}><Sparkles className="h-3.5 w-3.5" />{t("automationTab.askAiToTune")}</Button>
        </div>
        <Toggle checked={settings.alertAnalysis} onChange={(value) => patch({ alertAnalysis: value })} label={t("automationTab.runAReadOnly")} hint={t("automationTab.runsInTheBackground")} />
        <div className="flex flex-wrap items-center gap-3 text-sm">
          {Object.entries(sourceLabels).map(([key, label]) => (
            <label key={key} className="flex items-center gap-1.5">
              <Checkbox checked={settings.alertSources.includes(key)} onChange={(event) => patch({ alertSources: event.target.checked ? [...settings.alertSources, key] : settings.alertSources.filter((item) => item !== key) })} />
              {tx(label[0], label[1])}
            </label>
          ))}
        </div>
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <label className="flex items-center gap-2">{t("automationTab.minimumLevel")}
            <Select className={`w-auto ${field}`} value={settings.alertMinLevel} onChange={(event) => patch({ alertMinLevel: event.target.value })}>
              <option value="warning">{t("automationTab.warningAndAbove")}</option>
              <option value="critical">{t("automationTab.criticalOnly")}</option>
            </Select>
          </label>
          <label className="flex items-center gap-2">{t("automationTab.cooldownMin")}
            <Input type="number" min={1} max={1440} className={`w-auto ${cn(field, "w-24")}`} value={settings.cooldownMinutes} onChange={(event) => patch({ cooldownMinutes: Number(event.target.value) })} />
          </label>
        </div>
        <Toggle checked={settings.learnKnowledge} onChange={(value) => patch({ learnKnowledge: value })} label={t("automationTab.saveConclusionsToThe")} hint={t("automationTab.markedAsUnverifiedAi")} />
      </section>
      <section className="space-y-3 rounded-xl border p-4">
        <p className="font-medium">{t("automationTab.scheduledAiInspection")}</p>
        <Toggle checked={settings.inspection} onChange={(value) => patch({ inspection: value })} label={t("automationTab.writeAHealthReport")} hint={t("automationTab.coversResourcesAlertsSecurity")} />
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <Select className={`w-auto ${field}`} value={settings.schedule} onChange={(event) => patch({ schedule: event.target.value })}>
            <option value="daily">{t("automationTab.daily")}</option>
            <option value="weekly">{t("automationTab.weekly")}</option>
          </Select>
          {settings.schedule === "weekly" && (
            <Select className={`w-auto ${field}`} value={settings.weekday} onChange={(event) => patch({ weekday: Number(event.target.value) })}>
              {weekdays.map((label, index) => <option key={index} value={index}>{label}</option>)}
            </Select>
          )}
          <Select className={`w-auto ${field}`} value={settings.hour} onChange={(event) => patch({ hour: Number(event.target.value) })}>
            {Array.from({ length: 24 }, (_, hour) => <option key={hour} value={hour}>{String(hour).padStart(2, "0")}:00</option>)}
          </Select>
          <Button size="sm" variant="outline" onClick={() => void runNow()} disabled={running || !settings.runAs}>{running ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{running ? t("automationTab.inspecting13Min") : t("automationTab.inspectNow")}</Button>
        </div>
        {settings.lastInspectionAt && <p className="text-xs text-muted-foreground">{t("automationTab.lastInspection")}{formatTimestamp(settings.lastInspectionAt)}</p>}
        {lastReport && (
          <div className="max-h-96 overflow-y-auto rounded-lg border bg-muted/20 p-3">
            <p className="mb-2 text-sm font-medium">{reportTitle(lastReport, tx)} {lastReport.status === "failed" && <Badge variant="danger">{t("automationTab.failed")}</Badge>}</p>
            {lastReport.error ? <p className="text-sm text-destructive">{lastReport.error}</p> : null}
            <div className="ai-answer"><AIMessageContent content={lastReport.content || ""} /></div>
            <ReportActions report={lastReport} />
          </div>
        )}
      </section>
      <section className="space-y-3 rounded-xl border p-4">
        <p className="font-medium">{t("automationTab.modelAndNotifications")}</p>
        <div className="flex flex-wrap items-center gap-3 text-sm">
          <Select className={`w-auto ${field}`} value={settings.providerId} onChange={(event) => { const next = providers.find((item) => providerID(item) === event.target.value); patch({ providerId: event.target.value, model: providerModel(next) }); }}>
            <option value="">{t("automationTab.defaultModel")}</option>
            {providers.map((item) => <option key={providerID(item)} value={providerID(item)}>{String(item.name || providerID(item))}</option>)}
          </Select>
          <Input className={`w-auto ${cn(field, "w-56")}`} placeholder={t("automationTab.modelBlankProviderDefault")} value={settings.model} onChange={(event) => patch({ model: event.target.value })} />
        </div>
        <Toggle checked={settings.notifyAnalysis} onChange={(value) => patch({ notifyAnalysis: value })} label={t("automationTab.sendAlertAnalysesTo")} />
        <Toggle checked={settings.notifyInspection} onChange={(value) => patch({ notifyInspection: value })} label={t("automationTab.sendInspectionSummariesTo")} />
        <div className="flex flex-wrap gap-3 text-sm">
          {channels.length === 0 ? <span className="text-xs text-muted-foreground">{t("automationTab.noChannelsYetAdd")}</span> : channels.map((channel) => (
            <label key={channel.id} className={cn("flex items-center gap-1.5", !channel.enabled && "opacity-50")}>
              <Checkbox checked={(settings.channels || []).includes(channel.id)} onChange={(event) => patch({ channels: event.target.checked ? [...(settings.channels || []), channel.id] : (settings.channels || []).filter((item) => item !== channel.id) })} />
              {channel.name || channel.type}
            </label>
          ))}
        </div>
        <p className="text-xs text-muted-foreground">{t("automationTab.withNoChannelTicked")}</p>
      </section>
      <div className="flex items-center justify-between gap-3">
        <p className="text-xs text-muted-foreground">{settings.runAsName ? t("automationTab.runsAsSavingSwitches", { name: settings.runAsName }) : t("automationTab.afterSavingAutomationRuns")}</p>
        <Button onClick={() => void save()} disabled={saving}>{saving ? <Loader2 className="h-4 w-4 animate-spin" /> : <Save className="h-4 w-4" />}{t("automationTab.save")}</Button>
      </div>
    </div>
  );
}
