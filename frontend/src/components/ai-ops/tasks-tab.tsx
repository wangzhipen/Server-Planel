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
    .catch((error) => toast(tx("读取失败", "Load failed"), errorMessage(error, t)));
  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => { void load(); }, []);
  const weekdays = [tx("周日", "Sun"), tx("周一", "Mon"), tx("周二", "Tue"), tx("周三", "Wed"), tx("周四", "Thu"), tx("周五", "Fri"), tx("周六", "Sat")];
  const pad = (value: number) => String(value).padStart(2, "0");
  const when = (task: ScheduledTask) => task.every === "hours" ? tx("每 {n} 小时", "Every {n} h", { n: task.everyHours || 6 }) : task.every === "weekly" ? tx("每{day} {time}", "{day} {time}", { day: weekdays[task.weekday] || "", time: `${pad(task.hour)}:${pad(task.minute)}` }) : tx("每天 {time}", "Daily {time}", { time: `${pad(task.hour)}:${pad(task.minute)}` });
  const hostLabel = (id?: string) => (id ? hostDisplayName(id, hosts.length ? hosts : undefined, t) : tx("全部主机", "All hosts"));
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
          <TaskAgentFields draft={draft} onChange={(next) => setDraft(next)} />
          {(draft.trigger || "schedule") === "webhook" && <TaskWebhook taskId={draft.id} hasWebhook={draft.hasWebhook} onCreated={() => { setDraft({ ...draft, hasWebhook: true }); void load(); }} />}
          <div className="flex flex-wrap items-center gap-2 text-sm">
            {(draft.trigger || "schedule") === "schedule" && <><Select aria-label={tx("频率", "Frequency")} className={`w-auto ${cn(field, "w-auto")}`} value={draft.every} onChange={(event) => setDraft({ ...draft, every: event.target.value as ScheduledTask["every"] })}>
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
            )}</>}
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
                <p className="text-xs text-muted-foreground">{(task.trigger || "schedule") === "schedule" ? when(task) : t(`agentTasks.triggers.${task.trigger}`)}{task.autonomy && task.autonomy !== "readonly" ? ` · ${t(`agentTasks.autonomies.${task.autonomy}`)}` : ""} · {hostLabel(task.hostId)} · {task.notify === "always" ? tx("每次推送", "always notifies") : task.notify === "never" ? tx("不推送", "no notifications") : tx("有问题时推送", "notifies on problems")}{task.lastRunAt ? ` · ${tx("上次", "last")} ${formatTimestamp(task.lastRunAt)}` : ""}</p>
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
