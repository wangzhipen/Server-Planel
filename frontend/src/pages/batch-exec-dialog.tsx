import { useEffect, useMemo, useState } from "react";
import { BookMarked, Layers, ListTree, Loader2, Play, Save, Trash2 } from "lucide-react";
import { appPath } from "@/app/routes";
import { v8Api } from "@/api/v8";
import { hostGroupApi, type HostTag } from "@/api/account";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { useToast } from "@/components/ui/toast";
import { errorMessage } from "@/errors";
import "@/i18n/pages/inspection-fixes";
import { useI18n } from "@/i18n";
import { groupResults, missingParams, placeholders, renderCommand, waveCount } from "@/lib/batch-jobs";
import { cn } from "@/lib/utils";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { PlainButton } from "@/components/ui/plain-button";
import { Select } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { useConfirm } from "@/components/confirm-dialog";

type HostRow = { id: string; name?: string; address?: string; enabled?: boolean; os?: string };
type BatchResult = { hostId: string; hostName: string; state: "queued" | "running" | "success" | "failed" | "cancelled"; exitCode: number; output?: string; error?: string; durationMs: number };
type Batch = { id: string; command: string; root?: boolean; done: boolean; cancelled?: boolean; results: BatchResult[]; script?: string; wave?: number; waves?: number; paused?: boolean; pauseReason?: "canary" | "failures"; failurePercent?: number };
type ScriptParam = { name: string; label?: string; default?: string };
type Script = { id: string; name: string; description?: string; body: string; params: ScriptParam[]; hostTags?: string[] };

const select = "h-8 rounded-md border bg-background px-2 text-sm";
const input = "h-8 w-full rounded-md border bg-background px-2 text-sm";

/** BatchExecDialog: one command or library script on several hosts, eight at a time, optionally in waves. */
const maxCommandBytes = 8000;

export function BatchExecDialog({ open, onOpenChange, hosts, initialHostId }: { open: boolean; onOpenChange: (open: boolean) => void; hosts: HostRow[]; initialHostId?: string }) {
  const { tx, t } = useI18n();
  const { toast } = useToast();
  const [confirm, confirmDialog] = useConfirm();
  const [selected, setSelected] = useState<string[]>(initialHostId ? [initialHostId] : []);
  const [command, setCommand] = useState("");
  const commandBytes = new TextEncoder().encode(command.trim()).length;
  const [timeout, setTimeoutSeconds] = useState(120);
  const [approved, setApproved] = useState(false);
  const [asRoot, setAsRoot] = useState(false);
  const [waveSize, setWaveSize] = useState(0);
  const [canary, setCanary] = useState(false);
  const [failurePercent, setFailurePercent] = useState(0);
  const [values, setValues] = useState<Record<string, string>>({});
  const [scripts, setScripts] = useState<Script[] | null>(null);
  const [scriptId, setScriptId] = useState("");
  const [saving, setSaving] = useState<{ name: string; description: string; hostTags: string[] } | null>(null);
  const [tags, setTags] = useState<HostTag[] | null>(null);
  const [batch, setBatch] = useState<Batch | null>(null);
  const [expanded, setExpanded] = useState<string>("");
  const [view, setView] = useState<"hosts" | "compare">("hosts");
  const [busy, setBusy] = useState(false);
  const usable = hosts.filter((host) => host.enabled !== false);
  const script = scripts?.find((item) => item.id === scriptId);
  const names = useMemo(() => placeholders(command), [command]);
  const missing = missingParams(command, values);
  const waves = waveCount(selected.length, waveSize);

  useEffect(() => {
    if (!open || scripts) return;
    v8Api.call<{ scripts: Script[] }>("GET", "/api/v8/batch-scripts").then((response) => setScripts(response.scripts || [])).catch(() => setScripts([]));
  }, [open, scripts]);

  // Tags limit where the terminal's snippet bar offers a script.
  useEffect(() => {
    if (!saving || tags) return;
    hostGroupApi.list().then((response) => setTags(response.tags || [])).catch(() => setTags([]));
  }, [saving, tags]);

  useEffect(() => {
    if (!batch || batch.done) return;
    const timer = window.setInterval(() => {
      v8Api.call<{ batch: Batch }>("GET", `/api/v8/batch-exec/${batch.id}`).then((response) => setBatch(response.batch)).catch(() => undefined);
    }, 1000);
    return () => window.clearInterval(timer);
  }, [batch]);

  function pickScript(id: string) {
    setScriptId(id);
    setSaving(null);
    const next = scripts?.find((item) => item.id === id);
    if (!next) return;
    setCommand(next.body);
    setValues(Object.fromEntries(next.params.map((param) => [param.name, param.default || ""])));
    setApproved(false);
  }

  async function saveScript(name: string, description: string, hostTags: string[]) {
    try {
      const params = names.map((param) => script?.params.find((item) => item.name === param) || { name: param, default: values[param] || "" });
      const response = await v8Api.call<{ script: Script }>("PUT", "/api/v8/batch-scripts", { id: saving ? "" : scriptId, name, description, body: command.trim(), params, hostTags });
      setScripts((current) => [...(current || []).filter((item) => item.id !== response.script.id), response.script].sort((a, b) => a.name.localeCompare(b.name)));
      setScriptId(response.script.id);
      setSaving(null);
      toast(tx("脚本已保存", "Script saved"));
    } catch (failure) {
      toast(t("core.operationFailed"), errorMessage(failure, t));
    }
  }

  async function deleteScript() {
    if (!script || !(await confirm(tx("保存的脚本「{name}」会被删除，已经跑过的任务不受影响。", "The saved script \"{name}\" is deleted; tasks it already ran are not affected.", { name: script.name }), { title: tx("删除脚本？", "Delete the script?"), confirmLabel: tx("删除", "Delete"), destructive: true }))) return;
    try {
      await v8Api.call("DELETE", `/api/v8/batch-scripts/${encodeURIComponent(script.id)}`);
      setScripts((current) => (current || []).filter((item) => item.id !== script.id));
      setScriptId("");
    } catch (failure) {
      toast(t("core.operationFailed"), errorMessage(failure, t));
    }
  }

  async function run() {
    setBusy(true);
    try {
      const params = Object.fromEntries(names.map((name) => [name, values[name] || ""]));
      const response = await v8Api.call<{ batch: Batch }>("POST", "/api/v8/batch-exec", { hostIds: selected, command: command.trim(), timeoutSeconds: timeout, asRoot, confirm: true, params, script: script && script.body.trim() === command.trim() ? script.name : "", waveSize: waves > 1 ? waveSize : 0, canary: waves > 1 && canary, failurePercent: waves > 1 ? failurePercent : 0 });
      setBatch(response.batch);
      setApproved(false);
      setExpanded("");
    } catch (failure) {
      toast(tx("执行失败", "Run failed"), errorMessage(failure, t));
    } finally {
      setBusy(false);
    }
  }

  async function resume() {
    if (!batch) return;
    try {
      const response = await v8Api.call<{ batch: Batch }>("POST", `/api/v8/batch-exec/${batch.id}/resume`);
      setBatch(response.batch);
    } catch (failure) {
      toast(tx("继续失败", "Resume failed"), errorMessage(failure, t));
    }
  }

  async function stop() {
    if (!batch) return;
    try {
      await v8Api.cancelTask(batch.id);
    } catch (failure) {
      toast(tx("取消失败", "Cancel failed"), errorMessage(failure, t));
    }
  }

  const ok = batch?.results.filter((item) => item.state === "success").length || 0;
  const bad = batch?.results.filter((item) => item.state === "failed").length || 0;
  const groups = useMemo(() => groupResults(batch?.results || []), [batch]);
  const running = batch !== null && !batch.done;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      {confirmDialog}
      <DialogContent className="max-w-3xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{tx("在多台主机上执行", "Run on several hosts")}</DialogTitle>
          <DialogDescription>{tx("命令或脚本库中的脚本在所选主机上并行执行（每次 8 台），可分批执行并在首批后确认、失败率过高时自动暂停；每台的执行都写入审计，并作为任务中心的任务保留。", "A command or library script runs on the chosen hosts in parallel (eight at a time). Runs can go in waves, wait for your go-ahead after the first wave, and pause when too many hosts fail; every host's run is audited and kept as a Task Center task.")}</DialogDescription>
        </DialogHeader>
        <div className="space-y-3">
          <div className="max-h-40 overflow-y-auto rounded-md border p-2">
            <label className="mb-1 flex items-center gap-2 text-xs font-medium"><Checkbox checked={selected.length === usable.length && usable.length > 0} onChange={(event) => setSelected(event.target.checked ? usable.map((host) => host.id) : [])} />{tx("全选", "All")} ({selected.length}/{usable.length})</label>
            <div className="grid gap-1 sm:grid-cols-2">
              {usable.map((host) => (
                <label key={host.id} className="flex min-w-0 items-center gap-2 text-sm">
                  <Checkbox checked={selected.includes(host.id)} onChange={(event) => setSelected((current) => event.target.checked ? [...current, host.id] : current.filter((id) => id !== host.id))} />
                  <span className="truncate">{host.name || host.address || host.id}</span>
                  {/windows/i.test(host.os || "") && <Badge variant="secondary" className="h-4 text-micro">PowerShell</Badge>}
                </label>
              ))}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            <BookMarked className="h-4 w-4 text-muted-foreground" />
            <Select className={cn(select, "min-w-0 flex-1 sm:max-w-xs")} value={scriptId} onChange={(event) => pickScript(event.target.value)} aria-label={tx("脚本库", "Script library")}>
              <option value="">{scripts === null ? tx("正在读取脚本库…", "Loading the library…") : scripts.length ? tx("从脚本库选择…", "Pick from the library…") : tx("脚本库为空", "The library is empty")}</option>
              {scripts?.map((item) => <option key={item.id} value={item.id}>{item.name}</option>)}
            </Select>
            {script && script.body.trim() !== command.trim() && command.trim() && <Button size="sm" variant="outline" onClick={() => void saveScript(script.name, script.description || "", script.hostTags || [])}><Save className="h-3.5 w-3.5" />{tx("更新脚本", "Update script")}</Button>}
            <Button size="sm" variant="ghost" disabled={!command.trim()} onClick={() => setSaving({ name: "", description: "", hostTags: [] })}><Save className="h-3.5 w-3.5" />{tx("另存为脚本", "Save as script")}</Button>
            {script && <Button size="sm" variant="ghost" onClick={() => void deleteScript()} aria-label={tx("删除脚本", "Delete script")}><Trash2 className="h-3.5 w-3.5" /></Button>}
          </div>
          {script?.description && <p className="text-xs text-muted-foreground">{script.description}</p>}
          {saving && (
            <form className="grid gap-2 rounded-md border p-2 sm:grid-cols-[1fr_2fr_auto]" onSubmit={(event) => { event.preventDefault(); if (saving.name.trim()) void saveScript(saving.name.trim(), saving.description.trim(), saving.hostTags); }}>
              <Input className={`w-auto ${input}`} autoFocus maxLength={120} placeholder={tx("脚本名称", "Script name")} value={saving.name} onChange={(event) => setSaving({ ...saving, name: event.target.value })} />
              <Input className={`w-auto ${input}`} maxLength={1000} placeholder={tx("说明（可选）", "Description (optional)")} value={saving.description} onChange={(event) => setSaving({ ...saving, description: event.target.value })} />
              {tags && tags.length > 0 && (
                <div className="flex flex-wrap items-center gap-1 text-xs sm:col-span-3">
                  <span className="text-muted-foreground">{tx("只在这些标签的主机上显示于终端快捷栏（不选则全部）：", "Offer in the terminal only on hosts tagged (none = everywhere):")}</span>
                  {tags.map((tag) => {
                    const on = saving.hostTags.includes(tag.id);
                    return <PlainButton key={tag.id} type="button" aria-pressed={on} className={cn("rounded-full border px-2 py-0.5", on ? "border-primary bg-primary/10 text-primary" : "text-muted-foreground hover:bg-muted")} onClick={() => setSaving({ ...saving, hostTags: on ? saving.hostTags.filter((id) => id !== tag.id) : [...saving.hostTags, tag.id] })}>{tag.name}</PlainButton>;
                  })}
                </div>
              )}
              <div className="flex gap-1"><Button size="sm" type="submit" disabled={!saving.name.trim()}>{tx("保存", "Save")}</Button><Button size="sm" type="button" variant="ghost" onClick={() => setSaving(null)}>{t("common.cancel")}</Button></div>
            </form>
          )}

          <Textarea className="min-h-20 w-full rounded-md border bg-background p-2 font-mono text-sm" value={command} onChange={(event) => { setCommand(event.target.value); setApproved(false); }} placeholder={tx("例如：systemctl restart {{service}}  （{{名称}} 是执行时填写的参数；Windows 主机用 PowerShell 语法）", "e.g. systemctl restart {{service}}  ({{name}} is a parameter filled in per run; PowerShell syntax on Windows hosts)")} />
          {commandBytes > maxCommandBytes * 0.75 && (
            <p className={commandBytes > maxCommandBytes ? "text-xs text-destructive" : "text-xs text-muted-foreground"}>
              {t("inspectionFixes.commandBytes", { n: commandBytes, max: maxCommandBytes })}
            </p>
          )}
          {names.length > 0 && (
            <div className="space-y-2 rounded-md border p-2">
              <div className="grid gap-2 sm:grid-cols-2">
                {names.map((name) => {
                  const param = script?.params.find((item) => item.name === name);
                  return (
                    <label key={name} className="space-y-1 text-xs">
                      <span className="text-muted-foreground">{param?.label || name} <code className="text-micro">{`{{${name}}}`}</code></span>
                      <Input className={`w-auto ${cn(input, missing.includes(name) && "border-warning")}`} value={values[name] || ""} maxLength={1000} onChange={(event) => { setValues((current) => ({ ...current, [name]: event.target.value })); setApproved(false); }} />
                    </label>
                  );
                })}
              </div>
              <div className="text-xs text-muted-foreground">{tx("将执行：", "Will run:")}<code className="mt-1 block max-h-24 overflow-auto whitespace-pre-wrap break-all rounded bg-muted/50 p-1.5 font-mono">{renderCommand(command.trim(), values)}</code></div>
            </div>
          )}

          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-sm">{tx("单台超时", "Timeout per host")}<Select className={`w-auto ${select}`} value={timeout} onChange={(event) => setTimeoutSeconds(Number(event.target.value))}><option value={30}>30s</option><option value={120}>2 min</option><option value={600}>10 min</option><option value={1800}>30 min</option></Select></label>
            <label className="flex items-center gap-2 text-sm"><Layers className="h-4 w-4 text-muted-foreground" />{tx("分批", "Waves")}<Select className={`w-auto ${select}`} value={waveSize} onChange={(event) => setWaveSize(Number(event.target.value))}><option value={0}>{tx("全部同时", "All at once")}</option>{[1, 2, 5, 10, 20].map((size) => <option key={size} value={size}>{tx("每批 {n} 台", "{n} per wave", { n: size })}</option>)}</Select></label>
            {waves > 1 && <span className="text-xs text-muted-foreground">{tx("共 {n} 批", "{n} waves", { n: waves })}</span>}
            {waves > 1 && <label className="flex items-center gap-2 text-sm" title={tx("第一批完成后暂停，确认结果再继续", "Pause after the first wave until you confirm")}><Checkbox checked={canary} onChange={(event) => setCanary(event.target.checked)} />{tx("首批后确认", "Confirm after first wave")}</label>}
            {waves > 1 && <label className="flex items-center gap-2 text-sm">{tx("失败率暂停", "Pause at failure rate")}<Select className={`w-auto ${select}`} value={failurePercent} onChange={(event) => setFailurePercent(Number(event.target.value))}><option value={0}>{tx("关闭", "Off")}</option>{[10, 25, 50].map((percent) => <option key={percent} value={percent}>≥ {percent}%</option>)}</Select></label>}
          </div>
          <div className="flex flex-wrap items-center gap-3">
            <label className="flex items-center gap-2 text-sm" title={tx("专用 Agent 平时以普通用户执行命令；勾选后经 root 通道执行，每台主机的执行都记入审计", "Dedicated Agents run commands as their own user; this runs them as root, and every host's run is audited")}><Checkbox checked={asRoot} onChange={(event) => { setAsRoot(event.target.checked); setApproved(false); }} />{tx("以 root 运行", "Run as root")}</label>
            <label className={`flex items-center gap-2 text-sm ${asRoot ? "text-amber-600 dark:text-amber-400" : ""}`}><Checkbox checked={approved} onChange={(event) => setApproved(event.target.checked)} />{asRoot ? tx("我确认以 root 身份在 {n} 台主机上执行这条命令", "I confirm running this command as root on {n} hosts", { n: selected.length }) : tx("我确认在 {n} 台主机上执行这条命令", "I confirm running this command on {n} hosts", { n: selected.length })}</label>
            <Button className="ml-auto" disabled={busy || !approved || !selected.length || !command.trim() || commandBytes > maxCommandBytes || missing.length > 0 || running} title={missing.length ? tx("请填写参数：{names}", "Fill in: {names}", { names: missing.join(", ") }) : undefined} onClick={() => void run()}>{busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Play className="h-4 w-4" />}{tx("执行", "Run")}</Button>
          </div>

          {batch && (
            <div className="space-y-1.5">
              {batch.paused && (
                <div className="flex flex-wrap items-center gap-2 rounded-md border border-warning/50 bg-warning/10 p-2 text-sm">
                  <span className="min-w-0 flex-1">{batch.pauseReason === "failures" ? tx("失败率达到 {p}%（失败 {bad}/{done}），已暂停。检查输出后决定是否继续。", "The failure rate reached {p}% ({bad} of {done} failed), so the run paused. Check the output before going on.", { p: batch.failurePercent || 0, bad, done: ok + bad }) : tx("第一批已完成（成功 {ok}，失败 {bad}），确认无误后继续下一批。", "The first wave is done ({ok} succeeded, {bad} failed); continue when it looks right.", { ok, bad })}</span>
                  <Button size="sm" onClick={() => void resume()}><Play className="h-3.5 w-3.5" />{tx("继续", "Continue")}</Button>
                  <Button size="sm" variant="outline" onClick={() => void stop()}>{tx("取消剩余", "Cancel the rest")}</Button>
                </div>
              )}
              <div className="flex flex-wrap items-center gap-2">
                <p className="min-w-0 flex-1 text-xs text-muted-foreground">
                  {batch.done ? (batch.cancelled ? tx("已取消：成功 {ok}，失败 {bad}", "Cancelled: {ok} succeeded, {bad} failed", { ok, bad }) : tx("完成：成功 {ok}，失败 {bad}", "Done: {ok} succeeded, {bad} failed", { ok, bad })) : tx("执行中 {n}/{total}", "Running {n}/{total}", { n: ok + bad, total: batch.results.length })}
                  {(batch.waves || 0) > 1 && !batch.done && ` · ${tx("第 {w}/{n} 批", "wave {w} of {n}", { w: batch.wave || 1, n: batch.waves || 1 })}`}
                </p>
                <div className="flex rounded-md border p-0.5 text-xs">
                  <PlainButton type="button" className={cn("rounded px-2 py-0.5", view === "hosts" && "bg-muted font-medium")} onClick={() => setView("hosts")}>{tx("按主机", "By host")}</PlainButton>
                  <PlainButton type="button" className={cn("inline-flex items-center gap-1 rounded px-2 py-0.5", view === "compare" && "bg-muted font-medium")} onClick={() => setView("compare")}><ListTree className="h-3 w-3" />{tx("对比输出", "Compare")}</PlainButton>
                </div>
                {running && !batch.paused && <Button size="sm" variant="outline" onClick={() => void stop()}>{tx("取消", "Cancel")}</Button>}
                <a className="text-xs text-primary hover:underline" href={appPath(`/tasks?task=${encodeURIComponent(batch.id)}`)}>{tx("在任务中心查看", "Open in Task Center")}</a>
              </div>
              {view === "hosts" ? (
                <ul className="max-h-80 divide-y overflow-y-auto rounded-md border text-sm">
                  {batch.results.map((item, index) => (
                    <li key={item.hostId || index}>
                      <PlainButton type="button" className="flex w-full items-center gap-2 px-3 py-1.5 text-left hover:bg-muted" onClick={() => setExpanded(expanded === item.hostId ? "" : item.hostId)}>
                        {item.state === "running" || (item.state === "queued" && !batch.paused) ? <Loader2 className="h-3.5 w-3.5 animate-spin text-muted-foreground" /> : <span className={`h-2 w-2 rounded-full ${item.state === "success" ? "bg-emerald-500" : item.state === "cancelled" || item.state === "queued" ? "bg-muted-foreground" : "bg-destructive"}`} />}
                        <span className="min-w-0 flex-1 truncate">{item.hostName}</span>
                        {(item.state === "success" || item.state === "failed") && <span className="text-xs text-muted-foreground">exit {item.exitCode} · {(item.durationMs / 1000).toFixed(1)}s</span>}
                        {item.state === "queued" && batch.paused && <span className="text-xs text-muted-foreground">{tx("等待中", "Waiting")}</span>}
                        {item.state === "cancelled" && <span className="text-xs text-muted-foreground">{tx("已取消", "Cancelled")}</span>}
                      </PlainButton>
                      {expanded === item.hostId && <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-all bg-muted/40 px-3 py-2 font-mono text-xs">{item.error ? `${item.error}\n` : ""}{item.output || tx("（无输出）", "(no output)")}</pre>}
                    </li>
                  ))}
                </ul>
              ) : groups.length === 0 ? (
                <p className="rounded-md border p-3 text-sm text-muted-foreground">{tx("还没有主机完成。", "No host has finished yet.")}</p>
              ) : (
                <ul className="max-h-96 space-y-2 overflow-y-auto">
                  {groups.length > 1 && <li className="text-xs text-muted-foreground">{tx("{n} 种不同结果", "{n} different outcomes", { n: groups.length })}</li>}
                  {groups.map((group) => (
                    <li key={group.key} className={cn("rounded-md border text-sm", group.state === "failed" && "border-destructive/40")}>
                      <div className="flex flex-wrap items-center gap-2 border-b px-3 py-1.5">
                        <span className={`h-2 w-2 rounded-full ${group.state === "success" ? "bg-emerald-500" : "bg-destructive"}`} />
                        <span className="font-medium">{tx("{n} 台", "{n} hosts", { n: group.hosts.length })}</span>
                        <span className="text-xs text-muted-foreground">exit {group.exitCode}</span>
                        <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground" title={group.hosts.map((host) => host.hostName).join(", ")}>{group.hosts.map((host) => host.hostName).join(", ")}</span>
                      </div>
                      <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all bg-muted/40 px-3 py-2 font-mono text-xs">{group.output || tx("（无输出）", "(no output)")}</pre>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}
