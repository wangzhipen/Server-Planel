// Runbooks: saved step lists the assistant follows.
import { EmptyState } from "@/components/ui/states";
import { useEffect, useState } from "react";
import { ListChecks, Loader2, Play, Plus, Save, Trash2 } from "lucide-react";
import { v8Api } from "@/api/v8";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import { useConfirm } from "@/components/confirm-dialog";
import { useI18n } from "@/i18n";
import { errorMessage } from "@/errors";
import { cn } from "@/lib/utils";
import { askAI } from "@/lib/ask-ai";
import { askPrompts } from "@/lib/ask-prompts";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { type HostRow } from "@/components/ai-ops/host-access-tab";
import { field } from "@/components/ai-ops/shared";

type RunbookAction = { title: string; command: string; check?: string; rollback?: string; timeoutSeconds?: number };

type Runbook = { id?: string; name: string; description?: string; steps: string; actions?: RunbookAction[]; updatedAt?: string };

function sampleRunbooks(tx: (zh: string, en: string) => string): Runbook[] {
  return [
    { name: tx("磁盘空间不足", "Disk almost full"), description: tx("根分区或数据盘使用率超过 85%", "Root or data volume above 85%"), steps: tx("1. df -h 与 du 找出占用最大的目录（/var/log、/var/lib/docker、/tmp、备份目录）\n2. journalctl --vacuum-size=500M 清理系统日志；清理已轮转的旧日志（*.gz、*.1）\n3. 有 Docker 时清理悬空镜像与已停止容器（docker image prune、docker container prune）\n4. 再次 df -h 确认使用率回落，列出仍然较大的目录供用户决定", "1. df -h and du to find the biggest directories (/var/log, /var/lib/docker, /tmp, backups)\n2. journalctl --vacuum-size=500M; remove rotated logs (*.gz, *.1)\n3. With Docker, prune dangling images and stopped containers\n4. df -h again and list what is still large for the user to decide") },
    { name: tx("网站 502 / 504", "Site returns 502 / 504"), description: tx("Nginx 返回网关错误", "Nginx answers with a gateway error"), steps: tx("1. 查看 Nginx error.log 最近的错误，确认上游地址和端口\n2. 检查上游服务（PHP-FPM / Node / Java 等）是否运行、端口是否在监听\n3. 查看上游服务日志与资源（内存、连接数、慢请求）\n4. 上游挂了就重启它；超时类问题适当调大 proxy_read_timeout / fastcgi_read_timeout（用 config_edit，nginx -t 校验后重载）\n5. curl 验证站点恢复", "1. Read recent errors in the Nginx error.log and confirm the upstream address and port\n2. Check that the upstream (PHP-FPM / Node / Java …) runs and listens\n3. Look at upstream logs and resources (memory, connections, slow requests)\n4. Restart a dead upstream; for timeouts raise proxy_read_timeout / fastcgi_read_timeout with config_edit (nginx -t, then reload)\n5. Verify with curl") },
    { name: tx("服务异常退出", "Service keeps failing"), description: tx("systemd 服务 failed 或反复重启", "A systemd unit is failed or restarting"), steps: tx("1. systemctl status 与 journalctl -u 查看最近 100 行日志，找出退出原因\n2. 检查配置文件语法、端口冲突、磁盘与内存\n3. 修复原因后重启服务\n4. 确认 systemctl is-active 为 active，并观察 1 分钟内没有再次退出", "1. systemctl status and the last 100 journal lines to find why it exits\n2. Check config syntax, port conflicts, disk and memory\n3. Fix the cause and restart the unit\n4. Confirm it is active and stays up for a minute") },
  ];
}

export function RunbooksTab({ onRun }: { onRun: () => void }) {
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
      {!items.length && !draft && <EmptyState title={tx("还没有预案", "No runbooks yet")} className="py-6" />}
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
