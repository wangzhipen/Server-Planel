// Scheduled assistant tasks.
import { hostDisplayName } from "@/lib/host-name";
import { useEffect, useState } from "react";
import { Loader2, Play, Plus, Save, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { formatTimestamp } from "@/lib/formatters";
import { cn } from "@/lib/utils";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { type HostRow } from "@/components/ai-ops/host-access-tab";
import { field } from "@/components/ai-ops/shared";
import { type AgentFields, TaskAgentFields, TaskWebhook } from "@/components/ai-ops/task-agent-fields";
import "@/i18n/pages/tasks-tab";

type ScheduledTask = { id?: string; name: string; prompt: string; hostId?: string; every: "daily" | "weekly" | "hours"; everyHours?: number; hour: number; minute: number; weekday: number; notify: "always" | "issues" | "never"; enabled: boolean; lastRunAt?: string; lastStatus?: string; lastSummary?: string } & AgentFields;

const blankTask: ScheduledTask = { name: "", prompt: "", hostId: "", every: "daily", everyHours: 6, hour: 9, minute: 0, weekday: 1, notify: "issues", enabled: true, trigger: "schedule", autonomy: "readonly", maxTokens: 0, knowledge: false };

function taskTemplates(tx: (zh: string, en: string) => string): ScheduledTask[] {
  return [
    { ...blankTask, name: tx("每日健康检查", "Daily health check"), prompt: tx("检查所有主机的磁盘、内存、负载和在线状态，以及 30 天内到期的 SSL 证书；磁盘超过 85%、证书即将到期或主机离线算问题。", "Check every host's disk, memory, load and status, and SSL certificates expiring within 30 days; disk above 85%, expiring certificates or offline hosts are problems."), hour: 9 },
    { ...blankTask, name: tx("服务与错误日志", "Services and error logs"), prompt: tx("检查各主机 failed 状态的 systemd 服务，以及最近 6 小时系统日志里的错误；有失败的服务或反复出现的错误算问题。", "Look for failed systemd units and errors in the last 6 hours of system logs on each host; failed units or repeating errors are problems."), every: "hours", everyHours: 6 },
    { ...blankTask, name: tx("每周备份核对", "Weekly backup check"), prompt: tx("核对备份策略最近一周是否都按时成功，并列出最近一次成功备份的时间；有失败或超过 2 天没有成功备份算问题。", "Confirm every backup policy succeeded on time this week and list each one's last success; failures or no success for 2 days are problems."), every: "weekly", weekday: 1, hour: 8 },
  ];
}

export function TasksTab() {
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
    .catch((error) => toast(t("tasksTab.loadFailed"), errorMessage(error, t)));
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { void load(); }, []);
  const weekdays = [t("tasksTab.sun"), t("tasksTab.mon"), t("tasksTab.tue"), t("tasksTab.wed"), t("tasksTab.thu"), t("tasksTab.fri"), t("tasksTab.sat")];
  const pad = (value: number) => String(value).padStart(2, "0");
  const when = (task: ScheduledTask) => task.every === "hours" ? t("tasksTab.everyH", { n: task.everyHours || 6 }) : task.every === "weekly" ? t("tasksTab.text", { day: weekdays[task.weekday] || "", time: `${pad(task.hour)}:${pad(task.minute)}` }) : t("tasksTab.daily", { time: `${pad(task.hour)}:${pad(task.minute)}` });
  const hostLabel = (id?: string) => (id ? hostDisplayName(id, hosts.length ? hosts : undefined, t) : t("tasksTab.allHosts"));
  async function save(next: ScheduledTask[]) {
    setSaving(true);
    try {
      const response = await v8Api.call<{ tasks: ScheduledTask[] }>("PUT", "/api/v8/ai/tasks", { tasks: next });
      setItems(response.tasks || []);
      return true;
    } catch (error) {
      toast(t("tasksTab.saveFailed"), errorMessage(error, t));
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
    if (!(await confirm(t("tasksTab.deleteTheTask", { name: items[index].name }), { destructive: true, confirmLabel: t("tasksTab.delete") }))) return;
    await save(items.filter((_, position) => position !== index));
  }
  async function runNow(task: ScheduledTask) {
    if (!task.id) return;
    setRunning(task.id);
    try {
      await v8Api.call("POST", `/api/v8/ai/tasks/${encodeURIComponent(task.id)}/run`);
      toast(t("tasksTab.doneTheReportIs"));
    } catch (error) {
      toast(t("tasksTab.runFailed"), errorMessage(error, t));
    } finally {
      setRunning("");
      void load();
    }
  }
  if (!items) return <Loader2 className="h-5 w-5 animate-spin text-muted-foreground" />;
  const field = "h-9 w-full rounded-md border bg-background px-3 text-sm";
  const statusBadge = (task: ScheduledTask) => {
    if (task.lastStatus === "running") return <Badge variant="secondary">{t("tasksTab.running")}</Badge>;
    if (task.lastStatus === "issues") return <Badge variant="warning">{t("tasksTab.issuesFound")}</Badge>;
    if (task.lastStatus === "failed") return <Badge variant="danger">{t("tasksTab.failed")}</Badge>;
    if (task.lastStatus === "success") return <Badge variant="success">{t("tasksTab.ok")}</Badge>;
    return null;
  };
  return (
    <div className="space-y-3">
      {confirmDialog}
      <div className="flex flex-wrap items-center gap-2">
        <p className="min-w-0 flex-1 text-xs text-muted-foreground">{t("tasksTab.describeInASentence")}</p>
        <Button size="sm" onClick={() => setDraft({ ...blankTask, index: -1 })}><Plus className="h-3.5 w-3.5" />{t("tasksTab.newTask")}</Button>
      </div>
      {!items.length && !draft && (
        <div className="space-y-2 rounded-xl border border-dashed p-3">
          <p className="text-xs text-muted-foreground">{t("tasksTab.startFromATemplate")}</p>
          <div className="flex flex-wrap gap-1.5">
            {taskTemplates(tx).map((template) => <PlainButton key={template.name} type="button" onClick={() => setDraft({ ...template, index: -1 })} className="rounded-full bg-muted px-2.5 py-1 text-xs text-muted-foreground transition-colors hover:bg-primary/10 hover:text-foreground">{template.name}</PlainButton>)}
          </div>
        </div>
      )}
      {draft && (
        <div className="space-y-2 rounded-xl border p-3">
          <div className="grid gap-2 sm:grid-cols-2">
            <Input className={`w-auto ${field}`} value={draft.name} maxLength={80} placeholder={t("tasksTab.taskName")} onChange={(event) => setDraft({ ...draft, name: event.target.value })} />
            <Select aria-label={t("tasksTab.scope")} className={`w-auto ${field}`} value={draft.hostId || ""} onChange={(event) => setDraft({ ...draft, hostId: event.target.value })}>
              <option value="">{t("tasksTab.allHosts")}</option>
              {hosts.map((host) => <option key={host.id} value={host.id}>{host.name || host.address || host.id}</option>)}
            </Select>
          </div>
          <Textarea className={cn(field, "h-auto min-h-24 py-2")} value={draft.prompt} maxLength={2000} placeholder={t("tasksTab.whatToCheckAnd")} onChange={(event) => setDraft({ ...draft, prompt: event.target.value })} />
          <TaskAgentFields draft={draft} onChange={(next) => setDraft(next)} />
          {(draft.trigger || "schedule") === "webhook" && <TaskWebhook taskId={draft.id} hasWebhook={draft.hasWebhook} onCreated={() => { setDraft({ ...draft, hasWebhook: true }); void load(); }} />}
          <div className="flex flex-wrap items-center gap-2 text-sm">
            {(draft.trigger || "schedule") === "schedule" && <><Select aria-label={t("tasksTab.frequency")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.every} onChange={(event) => setDraft({ ...draft, every: event.target.value as ScheduledTask["every"] })}>
              <option value="daily">{t("tasksTab.daily2")}</option>
              <option value="weekly">{t("tasksTab.weekly")}</option>
              <option value="hours">{t("tasksTab.everyFewHours")}</option>
            </Select>
            {draft.every === "weekly" && (
              <Select aria-label={t("tasksTab.weekday")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.weekday} onChange={(event) => setDraft({ ...draft, weekday: Number(event.target.value) })}>
                {weekdays.map((day, index) => <option key={day} value={index}>{day}</option>)}
              </Select>
            )}
            {draft.every === "hours" ? (
              <label className="inline-flex items-center gap-1.5">{t("tasksTab.every")}<Input type="number" min={1} max={168} className={`w-auto ${cn(field, "w-20")}`} value={draft.everyHours || 6} onChange={(event) => setDraft({ ...draft, everyHours: Number(event.target.value) })} />{t("tasksTab.hours")}</label>
            ) : (
              <Input type="time" aria-label={t("tasksTab.time")} className={`w-auto ${cn(field, "w-32")}`} value={`${pad(draft.hour)}:${pad(draft.minute)}`} onChange={(event) => { const [hour, minute] = event.target.value.split(":").map(Number); setDraft({ ...draft, hour: hour || 0, minute: minute || 0 }); }} />
            )}</>}
            <Select aria-label={t("tasksTab.notify")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.notify} onChange={(event) => setDraft({ ...draft, notify: event.target.value as ScheduledTask["notify"] })}>
              <option value="issues">{t("tasksTab.notifyOnProblems")}</option>
              <option value="always">{t("tasksTab.alwaysNotify")}</option>
              <option value="never">{t("tasksTab.donTNotify")}</option>
            </Select>
          </div>
          <div className="flex justify-end gap-2">
            <Button size="sm" variant="outline" onClick={() => setDraft(null)}>{t("tasksTab.cancel")}</Button>
            <Button size="sm" disabled={saving || !draft.name.trim() || !draft.prompt.trim()} onClick={() => void saveDraft()}><Save className="h-3.5 w-3.5" />{t("tasksTab.save")}</Button>
          </div>
        </div>
      )}
      <div className="space-y-2">
        {items.map((task, index) => (
          <div key={task.id || index} className={cn("rounded-xl border p-3", !task.enabled && "opacity-60")}>
            <div className="flex flex-wrap items-start gap-2">
              <div className="min-w-0 flex-1">
                <p className="flex flex-wrap items-center gap-2 text-sm font-medium">{task.name}{statusBadge(task)}</p>
                <p className="text-xs text-muted-foreground">{(task.trigger || "schedule") === "schedule" ? when(task) : t(`agentTasks.triggers.${task.trigger}`)}{task.autonomy && task.autonomy !== "readonly" ? ` · ${t(`agentTasks.autonomies.${task.autonomy}`)}` : ""} · {hostLabel(task.hostId)} · {task.notify === "always" ? t("tasksTab.alwaysNotifies") : task.notify === "never" ? t("tasksTab.noNotifications") : t("tasksTab.notifiesOnProblems")}{task.lastRunAt ? ` · ${t("tasksTab.last")} ${formatTimestamp(task.lastRunAt)}` : ""}</p>
                {task.lastSummary && <p className="mt-1 line-clamp-2 text-xs">{task.lastSummary}</p>}
              </div>
              <Button size="sm" variant="outline" disabled={Boolean(running) || !task.id} onClick={() => void runNow(task)}>{running === task.id ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Play className="h-3.5 w-3.5" />}{t("tasksTab.runNow")}</Button>
              <Button size="sm" variant="outline" disabled={saving} onClick={() => void save(items.map((item, position) => (position === index ? { ...item, enabled: !item.enabled } : item)))}>{task.enabled ? t("tasksTab.pause") : t("tasksTab.enable")}</Button>
              <Button size="sm" variant="outline" onClick={() => setDraft({ ...task, index })}>{t("tasksTab.edit")}</Button>
              <Button size="icon" variant="ghost" className="h-8 w-8" aria-label={t("tasksTab.delete")} onClick={() => void remove(index)}><Trash2 className="h-3.5 w-3.5" /></Button>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}
